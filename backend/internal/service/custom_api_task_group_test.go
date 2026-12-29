//go:build unit

package service

import (
	"context"
	"testing"

	"github.com/stretchr/testify/require"
)

type missingCustomTaskGroup struct{ GroupRepository }

func (missingCustomTaskGroup) GetByID(context.Context, int64) (*Group, error) {
	return nil, ErrGroupNotFound
}

type customTaskGroupStore struct {
	*customAPITasks
	original *Group
	lookupID int64
}

func (s *customTaskGroupStore) GroupForSettlement(_ context.Context, id int64) (*Group, error) {
	s.lookupID = id
	if s.original == nil {
		return nil, ErrGroupNotFound
	}
	return s.original, nil
}

func TestCustomAPISettlementKeepsOriginalGroupAfterDeletion(t *testing.T) {
	const originalID = 9
	for _, tc := range []struct {
		name  string
		group *Group
	}{
		{"soft deleted", &Group{ID: originalID, RateMultiplier: 0.25}},
		{"missing", nil},
		{"wrong group", &Group{ID: 1, RateMultiplier: 3}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := &Group{ID: 1, RateMultiplier: 3}
			key := &APIKey{ID: 20, User: &User{ID: 10}, GroupID: &current.ID, Group: current}
			tasks := &customTaskGroupStore{customAPITasks: &customAPITasks{key: key}, original: tc.group}
			s := NewCustomUpstreamService(nil, tasks, missingCustomTaskGroup{}, nil, customAPIAccounts{})
			groupID := int64(originalID)
			task := &CustomAPITask{ID: 42, APIKeyID: key.ID, GroupID: &groupID, State: CustomTaskSucceeded}
			input, err := s.Settlement(t.Context(), task)
			require.Equal(t, groupID, tasks.lookupID)
			require.Same(t, current, key.Group)
			require.Equal(t, CustomTaskSucceeded, task.State)
			if tc.group == nil || tc.group.ID != groupID {
				require.ErrorIs(t, err, ErrGroupNotFound)
				require.Nil(t, input)
				return
			}
			require.NoError(t, err)
			require.Equal(t, groupID, *input.APIKey.GroupID)
			require.Equal(t, groupID, input.APIKey.Group.ID)
			require.Equal(t, 0.25, input.APIKey.Group.RateMultiplier)
		})
	}
}
