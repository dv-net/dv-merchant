package maliciousrequest

import (
	"context"
	"errors"
	"net/netip"
	"strconv"
	"strings"
	"time"

	"github.com/dv-net/dv-merchant/pkg/key_value"
)

const BanTTL = 600 * time.Second

type Logger interface {
	Warnw(msg string, keysAndValues ...any)
}

type BanStore struct {
	kv     key_value.IKeyValue
	prefix string
	ttl    time.Duration
}

func NewBanStore(kv key_value.IKeyValue, prefix string) *BanStore {
	return &BanStore{kv: kv, prefix: prefix, ttl: BanTTL}
}

func (s *BanStore) key(ip string) string {
	return s.prefix + ":malicious_request_ban:" + ip
}

func (s *BanStore) FindExpiresAt(ctx context.Context, ip string) (int64, bool, error) {
	raw, err := s.kv.Get(ctx, s.key(ip))
	if errors.Is(err, key_value.ErrEntryNotFound) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	value := strings.TrimSpace(raw.String())
	if value == "" {
		return 0, false, nil
	}
	for _, ch := range value {
		if ch < '0' || ch > '9' {
			return 0, false, nil
		}
	}
	expiresAt, err := strconv.ParseInt(value, 10, 64)
	if err != nil {
		return 0, false, err
	}
	if expiresAt <= time.Now().Unix() {
		return 0, false, nil
	}
	return expiresAt, true, nil
}

func (s *BanStore) Put(ctx context.Context, ip string, expiresAt int64) error {
	if _, live, err := s.FindExpiresAt(ctx, ip); err != nil || live {
		return err
	}
	return s.kv.Set(ctx, s.key(ip), strconv.FormatInt(expiresAt, 10), s.ttl)
}

type OfficeIps struct {
	addrs    []netip.Addr
	prefixes []netip.Prefix
}

func NewOfficeIps(entries []string) OfficeIps {
	var office OfficeIps
	for _, entry := range entries {
		entry = strings.TrimSpace(entry)
		if entry == "" {
			continue
		}
		if strings.Contains(entry, "/") {
			prefix, err := netip.ParsePrefix(entry)
			if err != nil {
				continue
			}
			office.prefixes = append(office.prefixes, prefix)
			continue
		}
		addr, err := netip.ParseAddr(entry)
		if err != nil {
			continue
		}
		office.addrs = append(office.addrs, addr.Unmap())
	}
	return office
}

func (o OfficeIps) Contains(ip string) bool {
	if ip == "" {
		return false
	}
	addr, err := netip.ParseAddr(ip)
	if err != nil {
		return false
	}
	addr = addr.Unmap()
	for _, known := range o.addrs {
		if known == addr {
			return true
		}
	}
	for _, prefix := range o.prefixes {
		if prefix.Contains(addr) {
			return true
		}
	}
	return false
}

type PathExclusions struct {
	prefixes []string
}

func NewPathExclusions(prefixes []string) PathExclusions {
	cleaned := make([]string, 0, len(prefixes))
	for _, prefix := range prefixes {
		prefix = strings.Trim(prefix, "/")
		if prefix != "" {
			cleaned = append(cleaned, prefix)
		}
	}
	return PathExclusions{prefixes: cleaned}
}

func (p PathExclusions) Matches(path string) bool {
	normalized := strings.Trim(path, "/")
	for _, prefix := range p.prefixes {
		if normalized == prefix || strings.HasPrefix(normalized, prefix+"/") {
			return true
		}
	}
	return false
}

type Input struct {
	Ctx       context.Context
	Method    string
	Path      string
	Query     string
	Body      any
	UserAgent string
	IP        string
	UserID    string
}

type RevokeFunc func(ctx context.Context, userID string) error

type Guard struct {
	Detector *Detector
	Bans     *BanStore
	Office   OfficeIps
	Paths    PathExclusions
	Log      Logger
	Revoke   RevokeFunc
}

func (g *Guard) Blocks(in Input) (bool, error) {
	if strings.EqualFold(in.Method, "OPTIONS") {
		return false, nil
	}
	if g.Paths.Matches(in.Path) {
		return false, nil
	}
	office := in.IP != "" && g.Office.Contains(in.IP)
	if !office {
		_, banned, err := g.Bans.FindExpiresAt(in.Ctx, in.IP)
		if err != nil {
			return false, err
		}
		if banned {
			return true, nil
		}
	}
	rule := g.Detector.Detect(in.Path, in.Query, in.Body, in.UserAgent)
	if rule == "" {
		return false, nil
	}
	if in.UserID != "" && g.Revoke != nil {
		if err := g.Revoke(in.Ctx, in.UserID); err != nil && g.Log != nil {
			g.Log.Warnw("malicious request session revoke failed", "user_id", in.UserID, "error", err)
		}
	}
	if !office {
		if err := g.Bans.Put(in.Ctx, in.IP, time.Now().Unix()+int64(BanTTL/time.Second)); err != nil && g.Log != nil {
			g.Log.Warnw("malicious request ban failed", "ip", in.IP, "error", err)
		}
	}
	if g.Log != nil {
		g.Log.Warnw("malicious request blocked", "rule", string(rule), "path", in.Path, "ip", in.IP, "user_id", in.UserID)
	}
	return true, nil
}
