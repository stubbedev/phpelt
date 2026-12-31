package convert

import (
	"math"
	"strconv"
	"strings"
	"testing"
)

// TestNumbersAreThoseOfPHP goes by what PHP 8.5 gives for the bits of a number: round($v, 2), that
// towards zero with two decimals, the number as a string, and round($v).
func TestNumbersAreThoseOfPHP(t *testing.T) {
	for line := range strings.Lines(testdata(t, "numbers.txt")) {
		fields := strings.Fields(line)
		bits, err := strconv.ParseUint(fields[0], 16, 64)
		if err != nil {
			t.Fatal(err)
		}
		value := math.Float64frombits(bits)
		got := []string{shownFloat(rounded(value, 2)), truncated(value), shownFloat(value), shownFloat(rounded(value, 0))}
		for i, want := range fields[1:] {
			if got[i] != want {
				t.Errorf("%v, field %d: %s, want %s", value, i+1, got[i], want)
			}
		}
	}
}
