//
// Description: Kiểm thử cách tính ngày hết hạn khi rơi vào tháng có ít ngày hơn,
// tháng Hai năm nhuận và khi thời điểm lưu cần được chuyển sang UTC.
//

package store

import (
	"testing"
	"time"
)

func TestRetentionExpiry(t *testing.T) {
	for _, tc := range []struct{ savedAt, want string }{
		{"2025-11-30T10:15:00Z", "2026-02-28T10:15:00Z"},
		{"2023-11-30T10:15:00Z", "2024-02-29T10:15:00Z"},
		{"2026-01-31T10:15:00+07:00", "2026-04-30T03:15:00Z"},
	} {
		savedAt, err := time.Parse(time.RFC3339, tc.savedAt)
		if err != nil {
			t.Fatal(err)
		}
		if got := retentionExpiry(savedAt).Format(time.RFC3339); got != tc.want {
			t.Errorf("retentionExpiry(%s) = %s, want %s", tc.savedAt, got, tc.want)
		}
	}
}
