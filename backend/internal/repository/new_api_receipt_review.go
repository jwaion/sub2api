package repository

import (
	"context"
	"encoding/json"

	"github.com/Wei-Shaw/sub2api/internal/service"
)

// The journal payload (including quoted cost and the attempt chain) remains
// immutable. Only the result is refined. This runs under the same row lock as
// the normal claim, wallet, quota, quote and canonical usage inserts.
func loadNewAPIReview(r *service.UsageBillingRecovery, raw []byte) error {
	if r.Event.Command.ReviewAccountFingerprint == "" {
		return nil
	}
	var result struct {
		Review *service.NewAPIReceiptReview `json:"receipt_review"`
	}
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &result); err != nil {
			return err
		}
	}
	r.Result.ReceiptReview = result.Review
	r.Event.ResolveNewAPIReview(result.Review)
	return nil
}

// Claim whole batches without holding a connection or row lock during HTTP.
// "checking" is deliberately not a successful observation. After a crash the
// original next_attempt_at remains due, so ambiguous attempts never go free.
func (r *usageBillingRepository) ClaimNewAPIReviews(ctx context.Context) ([]service.NewAPIReceiptJob, error) {
	rows, err := r.db.QueryContext(ctx, `WITH due AS (
		SELECT request_id,api_key_id FROM usage_billing_events
		WHERE state='pending' AND next_attempt_at>NOW()
		  AND staged_at<=NOW()-INTERVAL '30 seconds'
		  AND (result#>>'{receipt_review,state}'='waiting'
		    OR (result#>>'{receipt_review,state}'='once'
		      AND (result#>>'{receipt_review,windows,0,checked_at}')::bigint <= EXTRACT(EPOCH FROM NOW())-60))
		ORDER BY next_attempt_at,staged_at LIMIT 256 FOR UPDATE SKIP LOCKED
	)
	UPDATE usage_billing_events e SET result=jsonb_set(e.result,'{receipt_review,state}','"checking"')
	FROM due WHERE e.request_id=due.request_id AND e.api_key_id=due.api_key_id
	RETURNING e.request_id,e.api_key_id,e.request_fingerprint,e.payload,e.result->'receipt_review'`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var jobs []service.NewAPIReceiptJob
	for rows.Next() {
		var j service.NewAPIReceiptJob
		var payload, review []byte
		var fingerprint string
		if err = rows.Scan(&j.Key.RequestID, &j.Key.APIKeyID, &fingerprint, &payload, &review); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(payload, &j.Event); err != nil {
			return nil, err
		}
		if err = validateUsageBillingEvent(&j.Event, j.Key, fingerprint); err != nil {
			return nil, err
		}
		if err = json.Unmarshal(review, &j.Review); err != nil {
			return nil, err
		}
		jobs = append(jobs, j)
	}
	return jobs, rows.Err()
}

func (r *usageBillingRepository) SaveNewAPIReviews(ctx context.Context, jobs []service.NewAPIReceiptJob) error {
	type row struct {
		RequestID   string                      `json:"request_id"`
		APIKeyID    int64                       `json:"api_key_id"`
		Fingerprint string                      `json:"fingerprint"`
		Review      service.NewAPIReceiptReview `json:"review"`
	}
	updates := make([]row, 0, len(jobs))
	for i := range jobs {
		j := &jobs[i]
		updates = append(updates, row{j.Key.RequestID, j.Key.APIKeyID, j.Event.Command.RequestFingerprint, j.Review})
	}
	raw, err := json.Marshal(updates)
	if err != nil {
		return err
	}
	// CAS on the prior windows prevents a duplicate delivery of check #1
	// overwriting check #2. Late responses cannot change an expired decision.
	_, err = r.db.ExecContext(ctx, `UPDATE usage_billing_events e
		SET result=jsonb_build_object('receipt_review',v.review),
		    next_attempt_at=CASE WHEN v.review->>'state'='once' THEN e.next_attempt_at ELSE NOW() END
		FROM jsonb_to_recordset($1::jsonb) v(request_id text,api_key_id bigint,fingerprint text,review jsonb)
		WHERE e.request_id=v.request_id AND e.api_key_id=v.api_key_id
		  AND e.request_fingerprint=v.fingerprint AND e.state='pending' AND e.next_attempt_at>NOW()
		  AND e.result#>>'{receipt_review,state}'='checking'
		  AND CASE WHEN v.review->>'state' IN ('once','missing_twice','stale_page')
		      THEN COALESCE(e.result#>'{receipt_review,windows}','[]'::jsonb)=(v.review->'windows') - (-1)
		      ELSE e.result#>'{receipt_review,windows}' IS NOT DISTINCT FROM v.review->'windows' END`, string(raw))
	return err
}
