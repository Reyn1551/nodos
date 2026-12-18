package monitor

import (
	"math"
	"time"
)

// SamplePoint is one observation for trend forecasting.
type SamplePoint struct {
	Time  time.Time
	Value float64
}

// ForecastDaysUntil fits a least-squares line through points and returns how many days
// remain until the value reaches limit. ok is false when there is too little data
// (fewer than minPoints or a span shorter than minSpan) or the trend is flat/decreasing.
func ForecastDaysUntil(points []SamplePoint, limit float64, minPoints int, minSpan time.Duration) (days float64, ok bool) {
	if len(points) < minPoints || len(points) < 2 {
		return 0, false
	}
	first, last := points[0].Time, points[len(points)-1].Time
	if last.Sub(first) < minSpan {
		return 0, false
	}
	var sumX, sumY, sumXY, sumXX float64
	n := float64(len(points))
	for _, p := range points {
		x := p.Time.Sub(first).Hours() / 24
		sumX += x
		sumY += p.Value
		sumXY += x * p.Value
		sumXX += x * x
	}
	den := n*sumXX - sumX*sumX
	if den == 0 {
		return 0, false
	}
	slope := (n*sumXY - sumX*sumY) / den // units per day
	if slope <= 1e-6 || math.IsNaN(slope) {
		return 0, false
	}
	intercept := (sumY - slope*sumX) / n
	nowX := last.Sub(first).Hours() / 24
	current := intercept + slope*nowX
	if current >= limit {
		return 0, true
	}
	return (limit - current) / slope, true
}
