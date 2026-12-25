package roadmap

import (
	"testing"
	"time"
)

func TestComputeStreak(t *testing.T) {
	today := time.Date(2026, 12, 25, 10, 0, 0, 0, time.UTC)
	active := map[string]bool{
		"2026-12-25": true,
		"2026-12-24": true,
		"2026-12-23": true,
		"2026-12-21": true,
	}
	if s := ComputeStreak(active, today); s != 3 {
		t.Fatalf("streak = %d, want 3", s)
	}
	delete(active, "2026-12-25")
	if s := ComputeStreak(active, today); s != 2 {
		t.Fatalf("streak from yesterday = %d, want 2", s)
	}
}
