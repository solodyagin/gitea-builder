package auth

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"gitea-builder/internal/config"
	"gitea-builder/internal/testutil"
)

func TestDeviceFlowVerificationAndSingleUse(t *testing.T) {
	for _, test := range []struct {
		name   string
		change func(*testutil.OIDCServer)
		denied bool
	}{
		{"valid", func(*testutil.OIDCServer) {}, false},
		{"wrong audience", func(provider *testutil.OIDCServer) { provider.Audience = "other-client" }, true},
		{"wrong issuer", func(provider *testutil.OIDCServer) { provider.TokenIssuer = "https://wrong.example" }, true},
		{"expired ID token", func(provider *testutil.OIDCServer) { provider.Expired = true }, true},
		{"bad signature", func(provider *testutil.OIDCServer) { provider.InvalidSignature = true }, true},
		{"empty subject", func(provider *testutil.OIDCServer) { provider.Subject = "" }, true},
	} {
		t.Run(test.name, func(t *testing.T) {
			provider := testutil.OIDC(t)
			test.change(provider)
			flow := NewDeviceFlow(config.Zitadel{Enabled: true, Issuer: provider.URL, ClientID: "device-client"})
			now := time.Now()
			flow.now = func() time.Time { return now }
			authorization, err := flow.Start(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			serialized, _ := json.Marshal(authorization)
			if strings.Contains(string(serialized), "never-expose") || strings.Contains(string(serialized), "device_code") {
				t.Fatal("secret leaked")
			}
			pending, err := flow.Poll(context.Background(), authorization.FlowID)
			if err != nil || pending.Status != "authorization_pending" || provider.Polls.Load() != 0 {
				t.Fatal("early poll reached provider", pending, err)
			}
			now = now.Add(5 * time.Second)
			result, err := flow.Poll(context.Background(), authorization.FlowID)
			if test.denied {
				if !errors.Is(err, ErrDeviceDenied) {
					t.Fatal("untrusted identity accepted", result, err)
				}
			} else if err != nil || result.Subject != provider.Subject || result.Issuer != provider.URL {
				t.Fatal(result, err)
			}
			if _, err := flow.Poll(context.Background(), authorization.FlowID); !errors.Is(err, ErrDeviceUnknown) {
				t.Fatal("flow replay accepted", err)
			}
		})
	}
}

func TestDevicePendingSlowdownExpiryAndCancellation(t *testing.T) {
	provider := testutil.OIDC(t)
	flow := NewDeviceFlow(config.Zitadel{Enabled: true, Issuer: provider.URL, ClientID: "device-client"})
	now := time.Now()
	flow.now = func() time.Time { return now }
	authorization, err := flow.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	provider.TokenError = "authorization_pending"
	now = now.Add(5 * time.Second)
	result, err := flow.Poll(context.Background(), authorization.FlowID)
	if err != nil || result.Status != "authorization_pending" {
		t.Fatal(result, err)
	}
	provider.TokenError = "slow_down"
	now = now.Add(5 * time.Second)
	result, err = flow.Poll(context.Background(), authorization.FlowID)
	if err != nil || result.Interval != 10 || result.Status != "slow_down" {
		t.Fatal(result, err)
	}
	now = now.Add(5 * time.Second)
	flow.Poll(context.Background(), authorization.FlowID)
	if provider.Polls.Load() != 2 {
		t.Fatal("ignored slow_down")
	}
	now = now.Add(time.Minute)
	if _, err = flow.Poll(context.Background(), authorization.FlowID); !errors.Is(err, ErrDeviceExpired) {
		t.Fatal(err)
	}
	for _, code := range []string{"access_denied", "expired_token", "invalid_client"} {
		authorization, err = flow.Start(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		provider.TokenError = code
		now = now.Add(5 * time.Second)
		_, err = flow.Poll(context.Background(), authorization.FlowID)
		if err == nil || strings.Contains(err.Error(), "do-not-expose") {
			t.Fatal(err)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err = flow.Start(cancelled); err == nil {
		t.Fatal("cancelled request succeeded")
	}
	disabled := NewDeviceFlow(config.Zitadel{})
	if _, err = disabled.Start(context.Background()); !errors.Is(err, ErrDeviceUnavailable) {
		t.Fatal(err)
	}
}

func TestDeviceConcurrentPollsIssueIdentityOnce(t *testing.T) {
	provider := testutil.OIDC(t)
	flow := NewDeviceFlow(config.Zitadel{Enabled: true, Issuer: provider.URL, ClientID: "device-client"})
	now := time.Now()
	flow.now = func() time.Time { return now }
	authorization, err := flow.Start(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(5 * time.Second)
	results := make(chan DeviceResult, 10)
	var workers sync.WaitGroup
	for range 10 {
		workers.Go(func() { result, _ := flow.Poll(context.Background(), authorization.FlowID); results <- result })
	}
	workers.Wait()
	close(results)
	authorized := 0
	for result := range results {
		if result.Status == "authorized" {
			authorized++
		}
	}
	if authorized != 1 || provider.Polls.Load() != 1 {
		t.Fatal("concurrent flow replay", authorized, provider.Polls.Load())
	}
}
