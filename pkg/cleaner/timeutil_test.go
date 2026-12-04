package cleaner

import (
	"testing"
	"time"
)

func TestParseCreatedAt(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}

	if got, ok := parseCreatedAt("2024-01-01T00:00:00Z", location); !ok || !got.Equal(time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("parseCreatedAt(RFC3339) = %v, %v", got, ok)
	}
	if got, ok := parseCreatedAt("2024-01-01T08:30:00.123456789+08:00", location); !ok || got.Hour() != 8 || got.Minute() != 30 {
		t.Fatalf("parseCreatedAt(RFC3339Nano) = %v, %v", got, ok)
	}
	if got, ok := parseCreatedAt("2024-01-01 12:00:00", location); !ok || got.Hour() != 12 {
		t.Fatalf("parseCreatedAt(DateTime) = %v, %v", got, ok)
	}
	if got, ok := parseCreatedAt("2024-01-01", location); !ok || got.Day() != 1 {
		t.Fatalf("parseCreatedAt(DateOnly) = %v, %v", got, ok)
	}
	if _, ok := parseCreatedAt("not-a-time", location); ok {
		t.Fatal("parseCreatedAt(not-a-time) ok = true, want false")
	}
}

func TestDisplayTimeUsesLocalTimezone(t *testing.T) {
	location, err := time.LoadLocation("Asia/Shanghai")
	if err != nil {
		t.Fatal(err)
	}
	if got := displayTime("2024-01-01T20:00:00Z", location); got != "2024-01-02" {
		t.Fatalf("displayTime() = %q, want 2024-01-02", got)
	}
	if got := displayTime("2024-01-01", location); got != "2024-01-01" {
		t.Fatalf("displayTime() = %q, want 2024-01-01", got)
	}
}

func TestDisplayTimeFallbacks(t *testing.T) {
	location := time.UTC
	if got := displayTime("2024/01/02Txx:yy:zz", location); got != "2024/01/02" {
		t.Fatalf("displayTime() = %q, want 2024/01/02", got)
	}
	if got := displayTime("short", location); got != "short" {
		t.Fatalf("displayTime() = %q, want short", got)
	}
}
