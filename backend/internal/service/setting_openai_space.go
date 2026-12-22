package service

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"

	infraerrors "github.com/Wei-Shaw/sub2api/internal/pkg/errors"
)

const openAISpaceDomainsKey = "openai_space_filter_domains"

type spaceDomainList struct {
	raw     string
	domains []string
}

func normalizeSpaceDomains(input []string) ([]string, error) {
	invalid := func() error {
		return infraerrors.BadRequest("INVALID_OPENAI_SPACE_DOMAINS", "Provide up to 100 distinct DNS hostnames without scheme, path, port or wildcard")
	}
	if input == nil || len(input) > 100 {
		return nil, invalid()
	}
	hosts := make([]string, 0, len(input))
	for _, v := range input {
		host := strings.TrimSpace(v)
		if len(host) > 253 || !strings.Contains(host, ".") || net.ParseIP(host) != nil {
			return nil, invalid()
		}
		for _, label := range strings.Split(host, ".") {
			if len(label) < 1 || len(label) > 63 || label[0] == '-' || label[len(label)-1] == '-' {
				return nil, invalid()
			}
			for _, r := range label {
				if !strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-", r) {
					return nil, invalid()
				}
			}
		}
		host = strings.ToLower(host)
		if slices.Contains(hosts, host) {
			return nil, invalid()
		}
		hosts = append(hosts, host)
	}
	return hosts, nil
}

// Cache parsed lists by their exact stored value. Reading the shared setting
// also observes saves made on another gateway without a stale TTL window.
func (s *SettingService) spaceDomains(ctx context.Context) ([]string, error) {
	raw, err := s.settingRepo.GetValue(ctx, openAISpaceDomainsKey)
	if errors.Is(err, ErrSettingNotFound) {
		return []string{}, nil
	}
	if err != nil {
		return nil, err
	}
	old := s.openAISpaceDomains.Load()
	if old != nil && old.raw == raw {
		return old.domains, nil
	}
	var list []string
	if json.Unmarshal([]byte(raw), &list) != nil {
		return nil, errors.New("invalid OpenAI space domain list")
	}
	domains, err := normalizeSpaceDomains(list)
	if err != nil {
		return nil, err
	}
	s.openAISpaceDomains.CompareAndSwap(old, &spaceDomainList{raw, domains})
	return domains, nil
}

func (s *SettingService) OpenAISpaceDomains(ctx context.Context) ([]string, error) {
	hosts, err := s.spaceDomains(ctx)
	return slices.Clone(hosts), err
}

func (s *SettingService) SetOpenAISpaceDomains(ctx context.Context, input []string) ([]string, error) {
	list, err := normalizeSpaceDomains(input)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return nil, err
	}
	if err = s.settingRepo.Set(ctx, openAISpaceDomainsKey, string(raw)); err != nil {
		return nil, err
	}
	s.openAISpaceDomains.Store(&spaceDomainList{string(raw), slices.Clone(list)})
	return list, nil
}

func (s *OpenAIGatewayService) filterSpaceFor(ctx context.Context, account *Account, dest *url.URL) bool {
	if s == nil || s.settingService == nil || s.settingService.settingRepo == nil || account == nil || account.Platform != PlatformOpenAI || dest == nil || dest.Hostname() == "" {
		return false
	}
	switch dest.Scheme {
	case "http", "https", "ws", "wss":
	default:
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, time.Second)
	defer cancel()
	domains, err := s.settingService.spaceDomains(ctx)
	return err == nil && slices.Contains(domains, strings.ToLower(dest.Hostname()))
}
