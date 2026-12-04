//
// Description: Kiểm thử quy đổi timestamp cảm biến và thời điểm ghi sang UTC+7.
//

package telemetry

import (
	"testing"
	"time"
)

func TestSensorTimesInVietnam(t *testing.T) {
	receivedAt := time.Date(2026, time.December, 4, 19, 5, 0, 0, time.UTC)
	for _, tc := range []struct{ name, input, want string }{
		{"server clock", "", "2026/12/05 02:05:00"},
		{"explicit UTC", "2026-12-04T19:05:00Z", "2026/12/05 02:05:00"},
		{"explicit UTC+7", "2026-12-05T02:05:00+07:00", "2026/12/05 02:05:00"},
		{"legacy device clock", "2026/12/05 02:05:00", "2026/12/05 02:05:00"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := NormalizeSensorTimestamp(tc.input, receivedAt); got != tc.want {
				t.Errorf("timestamp = %q, want %q", got, tc.want)
			}
		})
	}
	if got, want := FormatSensorCreatedAt(receivedAt), "2026-12-05T02:05:00+07:00"; got != want {
		t.Errorf("created_at = %q, want %q", got, want)
	}
}
