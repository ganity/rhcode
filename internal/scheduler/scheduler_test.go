package scheduler

import (
	"testing"
	"time"
)

func TestComputeNextRunAliases(t *testing.T) {
	base := time.Date(2026, 4, 18, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		expr     string
		wantHour int
		wantMin  int
	}{
		{"@hourly", 11, 0},
		{"@daily", 0, 0},   // next day 0:00 UTC
		{"@weekly", 0, 0},  // next Monday 0:00 UTC
	}

	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			got := computeNextRun(tt.expr, base)
			if got == nil {
				t.Fatalf("expected non-nil result for %s", tt.expr)
			}
			if got.Hour() != tt.wantHour || got.Minute() != tt.wantMin {
				t.Errorf("computeNextRun(%s) = %v, want hour=%d min=%d", tt.expr, got, tt.wantHour, tt.wantMin)
			}
		})
	}
}

func TestComputeNextRun5Field(t *testing.T) {
	base := time.Date(2026, 4, 18, 10, 30, 0, 0, time.UTC)

	tests := []struct {
		name     string
		expr     string
		wantHour int
		wantMin  int
	}{
		{"every minute", "* * * * *", 10, 31},
		{"9am daily", "0 9 * * *", 9, 0},   // next day
		{"specific minute", "30 14 * * *", 14, 30}, // same day
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := computeNextRun(tt.expr, base)
			if got == nil {
				t.Fatalf("expected non-nil result for %s", tt.expr)
			}
			if got.Hour() != tt.wantHour || got.Minute() != tt.wantMin {
				t.Errorf("computeNextRun(%s) = %v, want hour=%d min=%d", tt.expr, got, tt.wantHour, tt.wantMin)
			}
		})
	}
}

func TestComputeNextRunInvalid(t *testing.T) {
	base := time.Now()
	tests := []string{"invalid", "1 2 3", ""}
	for _, expr := range tests {
		got := computeNextRun(expr, base)
		if got != nil {
			t.Errorf("computeNextRun(%q) = %v, want nil", expr, got)
		}
	}
}

func TestParseCronField(t *testing.T) {
	tests := []struct {
		expr    string
		min     int
		max     int
		count   int
		hasAll  bool
	}{
		{"*", 0, 59, 60, true},
		{"5", 0, 59, 1, false},
		{"1,15,30", 0, 59, 3, false},
		{"0-5", 0, 59, 6, false},
	}

	for _, tt := range tests {
		t.Run(tt.expr, func(t *testing.T) {
			result := parseCronField(tt.expr, tt.min, tt.max)
			if len(result) != tt.count {
				t.Errorf("parseCronField(%q) returned %d values, want %d", tt.expr, len(result), tt.count)
			}
			if tt.hasAll {
				for i := tt.min; i <= tt.max; i++ {
					if !result[i] {
						t.Errorf("parseCronField(%q) missing value %d", tt.expr, i)
					}
				}
			}
		})
	}
}
