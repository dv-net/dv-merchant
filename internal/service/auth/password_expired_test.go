package auth

import (
	"testing"
	"time"

	"github.com/dv-net/dv-merchant/internal/models"

	"github.com/jackc/pgx/v5/pgtype"
)

func TestIsPasswordExpired(t *testing.T) {
	now := time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)
	changedAt := func(ago time.Duration) *models.User {
		return &models.User{PasswordChangedAt: pgtype.Timestamp{Time: now.Add(-ago), Valid: true}}
	}

	tests := []struct {
		name   string
		usr    *models.User
		maxAge time.Duration
		want   bool
	}{
		{"unknown age is expired even with the check disabled", &models.User{}, 0, true},
		{"unknown age is expired", &models.User{}, 90 * 24 * time.Hour, true},
		{"age check disabled", changedAt(1000 * 24 * time.Hour), 0, false},
		{"fresh password", changedAt(24 * time.Hour), 90 * 24 * time.Hour, false},
		{"exactly max age is not expired", changedAt(90 * 24 * time.Hour), 90 * 24 * time.Hour, false},
		{"older than max age", changedAt(91 * 24 * time.Hour), 90 * 24 * time.Hour, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := isPasswordExpired(tt.usr, tt.maxAge, now); got != tt.want {
				t.Fatalf("isPasswordExpired() = %v, want %v", got, tt.want)
			}
		})
	}
}
