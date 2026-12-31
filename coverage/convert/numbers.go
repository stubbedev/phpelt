package convert

import (
	"math"
	"math/big"
	"strconv"

	"github.com/stubbedev/phpkit/consteval"
)

// wholeOf gives how many whole steps of a scale a positive number has, as PHP finds it, which takes a
// number that is no more than the nearest one to a step as that step.
func wholeOf(value, scale float64) float64 {
	whole := math.Floor(value * scale)
	if (whole+1)/scale == value {
		whole++
	}
	return whole
}

// rounded gives a positive number with so many decimals as PHP rounds it.
func rounded(value float64, decimals int) float64 {
	const exact = 1e16
	scale := math.Pow10(decimals)
	whole := wholeOf(value, scale)
	if whole >= exact {
		return value
	}
	if value >= (whole+0.5)/scale {
		whole++
	}
	return whole / scale
}

// shownFloat gives a number as PHP makes a string of it.
func shownFloat(value float64) string {
	text, _ := consteval.FloatValue(value).StringCast()
	return text
}

// truncated gives two decimals of a positive number, and leaves the others out.
func truncated(value float64) string {
	const scale, exact = 100, 1e16
	whole := wholeOf(value, scale)
	if whole >= exact {
		return twoDecimals(value)
	}
	return twoDecimals(whole / scale)
}

func twoDecimals(value float64) string { return strconv.FormatFloat(value, 'f', 2, 64) }

// hundred gives the covered share of a hundred, of something that is there.
func (t tally) hundred() float64 { return float64(t.covered) / float64(t.total) * 100 }

// truncated gives the covered share of a hundred with two decimals, and none where nothing is there.
func (t tally) truncated(none string) string {
	if t.total == 0 {
		return none
	}
	return truncated(t.hundred())
}

func (t tally) whole() bool { return t.covered == t.total }

// crapOf gives the CRAP index of code by its complexity and by how much of a hundred is covered.
func crapOf(complexity int, covered float64) string {
	const safe, exact = 95, 200
	switch {
	case covered == 0:
		return strconv.Itoa(complexity*complexity + complexity)
	case covered >= safe:
		return strconv.Itoa(complexity)
	}
	missed := new(big.Float).SetPrec(exact).SetFloat64(1 - covered/100)
	cube, _ := new(big.Float).SetPrec(exact).Mul(new(big.Float).SetPrec(exact).Mul(missed, missed), missed).Float64()
	return twoDecimals(float64(complexity*complexity)*cube + float64(complexity))
}
