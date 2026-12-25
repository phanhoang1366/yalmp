package main

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
)

//go:embed deploy/sai.laboratory-v1.json
var laboratoryJSON []byte

var featureIDs = [...]string{"T", "D", "S", "R", "V"}

type saiCurve [][]float64
type saiProfile struct {
	ID            string              `json:"id"`
	Version       int                 `json:"version"`
	Weights       map[string]float64  `json:"weights"`
	Curves        map[string]saiCurve `json:"curves"`
	LevelFraction float64             `json:"soil_level_fraction"`
	Tilt          int64               `json:"tilt_s"`
	Rate          int64               `json:"rate_s"`
	Bucket        int64               `json:"rate_bucket_s"`
	Soil          int64               `json:"soil_trend_s"`
	Wet           int64               `json:"wetness_s"`
	Vibration     int64               `json:"vibration_s"`
	Minimum       float64             `json:"minimum_coverage"`
	MotionGap     int64               `json:"max_motion_gap_ms"`
	Delay         int64               `json:"max_motion_delay_ms"`
	EnvGap        float64             `json:"max_env_gap_intervals"`
	PlateLookback int64               `json:"plate_lookback_s"`
	Disagreement  float64             `json:"disagreement_points"`
}

func loadSAI(path string) (saiProfile, error) {
	data := laboratoryJSON
	if path != "" {
		b, err := os.ReadFile(path)
		if err != nil {
			return saiProfile{}, err
		}
		data = b
	}
	return parseSAI(data)
}

func parseSAI(data []byte) (saiProfile, error) {
	var p saiProfile
	if err := decodeProfile(data, &p); err != nil {
		return p, err
	}
	return p, p.validate()
}

func decodeProfile(data []byte, target any) error {
	// JSON null must not quietly become a zero weight or breakpoint.
	tokens := json.NewDecoder(bytes.NewReader(data))
	for {
		v, e := tokens.Token()
		if e == io.EOF {
			break
		}
		if e != nil {
			return e
		}
		if v == nil {
			return errors.New("null profile parameter")
		}
	}
	d := json.NewDecoder(bytes.NewReader(data))
	d.DisallowUnknownFields()
	if e := d.Decode(target); e != nil {
		return e
	}
	if d.Decode(new(any)) != io.EOF {
		return errors.New("expected one profile")
	}
	return nil
}
func finiteScore(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
func (p saiProfile) validate() error {
	if !nodeID.MatchString(p.ID) || p.Version < 1 {
		return errors.New("invalid scoring profile identity")
	}
	var sum float64
	for _, k := range featureIDs {
		w, ok := p.Weights[k]
		if !ok || !finiteScore(w) || w < 0 || w > 1 {
			return fmt.Errorf("invalid %s weight", k)
		}
		sum += w
	}
	if len(p.Weights) != len(featureIDs) || math.Abs(sum-1) > 1e-9 {
		return errors.New("expected five weights totaling one")
	}
	if len(p.Curves) != 4 {
		return errors.New("expected T, D, S_level and S_trend curves")
	}
	for _, key := range []string{"T", "D", "S_level", "S_trend"} {
		curve := p.Curves[key]
		if len(curve) < 2 {
			return fmt.Errorf("missing %s breakpoints", key)
		}
		for i, v := range curve {
			if len(v) != 2 || !finiteScore(v[0]) || !finiteScore(v[1]) || v[0] < 0 || v[1] < 0 || v[1] > 100 ||
				key == "T" && v[0] > 180 || key == "S_level" && v[0] > 100 ||
				i == 0 && (v[0] != 0 || v[1] != 0) || i > 0 && (v[0] <= curve[i-1][0] || v[1] < curve[i-1][1]) {
				return fmt.Errorf("invalid %s breakpoint %d", key, i)
			}
		}
		if curve[len(curve)-1][1] != 100 {
			return fmt.Errorf("%s must reach 100", key)
		}
	}
	for _, seconds := range []int64{p.Tilt, p.Rate, p.Soil, p.Wet, p.Vibration, p.PlateLookback} {
		if seconds < 3 || seconds > 3600 {
			return errors.New("scoring windows must be 3 to 3600 seconds")
		}
	}
	if p.Bucket < 1 || p.Bucket > p.Rate/3 || p.Tilt > p.Rate || p.MotionGap < 1000 || p.MotionGap > p.Rate*1000 ||
		p.Delay < 1 || p.Delay > 5000 || !(p.Minimum > 0 && p.Minimum <= 1) || !(p.EnvGap >= 1 && p.EnvGap <= 3) ||
		!(p.LevelFraction > 0 && p.LevelFraction < 1) || !(p.Disagreement > 0 && p.Disagreement <= 100) {
		return errors.New("invalid scoring fraction, bucket, gap, delay or disagreement threshold")
	}
	return nil
}

// Only validated curves reach this function. Negative signed trends clamp
// to the first point; the original signed measurement stays in the result.
func (c saiCurve) normalize(x float64) *float64 {
	if !finiteScore(x) || len(c) == 0 {
		return nil
	}
	if x <= c[0][0] {
		v := c[0][1]
		return &v
	}
	for i := 1; i < len(c); i++ {
		a, b := c[i-1], c[i]
		if x <= b[0] {
			v := a[1] + (x-a[0])/(b[0]-a[0])*(b[1]-a[1])
			return &v
		}
	}
	v := c[len(c)-1][1]
	return &v
}
