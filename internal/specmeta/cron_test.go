package specmeta

import "testing"

func TestIsCronExpression(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name string
		expr string
		want bool
	}{
		{"daily at 3am", "0 3 * * *", true},
		{"every 15 minutes on weekday mornings", "*/15 9-17 * * 1-5", true},
		{"first of month", "0 0 1 * *", true},
		{"list of days", "30 4 1,15 * *", true},
		{"sunday as 7", "0 12 * * 7", true},
		{"stepped range", "0 9-18/2 * * *", true},
		{"empty", "", false},
		{"four fields", "* * * *", false},
		{"six fields", "* * * * * *", false},
		{"minute out of range", "60 * * * *", false},
		{"hour out of range", "* 24 * * *", false},
		{"day of month out of range", "0 0 32 * *", false},
		{"month out of range", "0 0 * 13 *", false},
		{"weekday out of range", "0 0 * * 8", false},
		{"nickname form", "@daily", false},
		{"named month", "0 3 * jan *", false},
		{"inverted range", "5-2 * * * *", false},
		{"zero step", "*/0 * * * *", false},
		{"letters", "a * * * *", false},
		{"empty list item", "0,,1 * * * *", false},
		{"negative number", "-1 * * * *", false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			if got := IsCronExpression(tt.expr); got != tt.want {
				t.Errorf("IsCronExpression(%q) = %v, want %v", tt.expr, got, tt.want)
			}
		})
	}
}
