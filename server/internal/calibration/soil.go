package calibration

import "math"

// SoilRange describes the ADC relative to the references. It does not
// describe signal quality or imply a physical water content.
type SoilRange struct {
	Input   float64 `json:"input_adc"`
	Status  string  `json:"status"`
	Clamped bool    `json:"clamped"`
}

// SoilUsable also protects readers of archived experiment snapshots.
func (p *Profile) SoilUsable() bool {
	return p != nil && p.Sensor == "soil" && p.valid()
}

func (p *Profile) SoilRange(adc float64) SoilRange {
	d := SoilRange{Input: adc, Status: "within_range"}
	switch {
	case !p.SoilUsable():
		d.Status = "calibration_unavailable"
	case math.IsNaN(adc) || adc < 0 || adc > 4095:
		d.Status = "invalid_input"
	case adc == float64(*p.Dry):
		d.Status = "at_dry_reference"
	case adc == float64(*p.Wet):
		d.Status = "at_wet_reference"
	case adc > float64(*p.Dry):
		d.Status, d.Clamped = "beyond_dry_reference", true
	case adc < float64(*p.Wet):
		d.Status, d.Clamped = "beyond_wet_reference", true
	}
	return d
}
