package maliciousrequest

import (
	"context"
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/pkg/key_value"
)

func TestGuardBanRules(t *testing.T) {
	t.Parallel()
	ctx := context.Background()

	t.Run("options does not ban", func(t *testing.T) {
		t.Parallel()
		bans := NewBanStore(key_value.NewInMemory(), "dv-merchant")
		guard := testGuard(bans, nil, nil)
		blocked, err := guard.Blocks(Input{Ctx: ctx, Method: "OPTIONS", Path: "/missing", Query: "q=%3Cscript%3E", IP: "198.51.100.31"})
		if err != nil || blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
		if _, ok, _ := bans.FindExpiresAt(ctx, "198.51.100.31"); ok {
			t.Fatal("options wrote a ban")
		}
	})

	t.Run("ban stays on that ip", func(t *testing.T) {
		t.Parallel()
		bans := NewBanStore(key_value.NewInMemory(), "dv-merchant")
		guard := testGuard(bans, nil, nil)
		ip := "198.51.100.16"
		blocked, err := guard.Blocks(Input{Ctx: ctx, Method: "GET", Path: "/missing", Query: "q=%3Cscript%3E", IP: ip})
		if err != nil || !blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
		expiresAt, ok, err := bans.FindExpiresAt(ctx, ip)
		if err != nil || !ok {
			t.Fatalf("ban missing: %v", err)
		}
		if expiresAt < time.Now().Unix()+590 || expiresAt > time.Now().Unix()+610 {
			t.Fatalf("expiry %d", expiresAt)
		}
		if _, err = guard.Blocks(Input{Ctx: ctx, Method: "GET", Path: "/missing", Query: "q=%3Cscript%3E", IP: ip}); err != nil {
			t.Fatal(err)
		}
		again, _, _ := bans.FindExpiresAt(ctx, ip)
		if again != expiresAt {
			t.Fatalf("expiry moved from %d to %d", expiresAt, again)
		}
		other, err := guard.Blocks(Input{Ctx: ctx, Method: "GET", Path: "/ok", IP: "198.51.100.14"})
		if err != nil || other {
			t.Fatalf("other ip blocked=%v err=%v", other, err)
		}
	})

	t.Run("office ip does not write and ignores an existing ban", func(t *testing.T) {
		t.Parallel()
		bans := NewBanStore(key_value.NewInMemory(), "dv-merchant")
		ip := "203.0.113.50"
		guard := testGuard(bans, []string{ip}, nil)
		blocked, err := guard.Blocks(Input{Ctx: ctx, Method: "POST", Path: "/missing", Body: map[string]any{"comment": "<script>alert(1)</script>"}, IP: ip})
		if err != nil || !blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
		if _, ok, _ := bans.FindExpiresAt(ctx, ip); ok {
			t.Fatal("office ip was banned")
		}
		if err = bans.Put(ctx, ip, time.Now().Unix()+600); err != nil {
			t.Fatal(err)
		}
		blocked, err = guard.Blocks(Input{Ctx: ctx, Method: "GET", Path: "/ok", IP: ip})
		if err != nil || blocked {
			t.Fatalf("existing office ban blocked=%v err=%v", blocked, err)
		}
	})

	t.Run("excluded path is not banned", func(t *testing.T) {
		t.Parallel()
		bans := NewBanStore(key_value.NewInMemory(), "dv-merchant")
		guard := testGuard(bans, nil, []string{"webhook"})
		ip := "198.51.100.19"
		blocked, err := guard.Blocks(Input{
			Ctx:    ctx,
			Method: "POST",
			Path:   "webhook/merchant/dv",
			Body:   map[string]any{"text": "<script>alert(1)</script>"},
			IP:     ip,
		})
		if err != nil || blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
		if _, ok, _ := bans.FindExpiresAt(ctx, ip); ok {
			t.Fatal("excluded path wrote a ban")
		}
	})

	t.Run("response log keeps the rule off the client fields", func(t *testing.T) {
		t.Parallel()
		bans := NewBanStore(key_value.NewInMemory(), "dv-merchant")
		log := &captureLog{}
		revoked := ""
		guard := testGuard(bans, nil, nil)
		guard.Log = log
		guard.Revoke = func(_ context.Context, userID string) error {
			revoked = userID
			return nil
		}
		blocked, err := guard.Blocks(Input{Ctx: ctx, Method: "GET", Path: "/missing", Query: "q=%3Cscript%3E", IP: "198.51.100.10", UserID: "user-1"})
		if err != nil || !blocked {
			t.Fatalf("blocked=%v err=%v", blocked, err)
		}
		if revoked != "user-1" {
			t.Fatalf("revoked %q", revoked)
		}
		if log.rule != "xss_script" || log.path != "/missing" || log.ip != "198.51.100.10" || log.userID != "user-1" {
			t.Fatalf("log %+v", log)
		}
	})
}

func testGuard(bans *BanStore, office, prefixes []string) *Guard {
	return &Guard{
		Detector: NewDetector(),
		Bans:     bans,
		Office:   NewOfficeIps(office),
		Paths:    NewPathExclusions(prefixes),
	}
}

type captureLog struct {
	rule   string
	path   string
	ip     string
	userID string
}

func (l *captureLog) Warnw(_ string, keysAndValues ...any) {
	for i := 0; i+1 < len(keysAndValues); i += 2 {
		key, _ := keysAndValues[i].(string)
		switch key {
		case "rule":
			l.rule, _ = keysAndValues[i+1].(string)
		case "path":
			l.path, _ = keysAndValues[i+1].(string)
		case "ip":
			l.ip, _ = keysAndValues[i+1].(string)
		case "user_id":
			l.userID, _ = keysAndValues[i+1].(string)
		}
	}
}
