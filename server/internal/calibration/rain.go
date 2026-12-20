package calibration

type State string

const (
	Unknown State = ""
	Wet     State = "Wet"
	Dry     State = "Dry"
)

type Plate struct {
	profile          *Profile
	state, candidate State
	count            int
	last             int64
}

// Observe consumes distinct observations in chronological order. Invalid data
// interrupts confirmation without changing the last established state.
func (r *Plate) Observe(p *Profile, at int64, raw *int) State {
	if r.profile != p {
		*r = Plate{profile: p}
	}
	if p == nil {
		return Unknown
	}
	if raw == nil || at-r.last > p.MaxGap {
		r.count = 0
	}
	r.last = at
	if raw == nil {
		return Unknown
	}
	var next State
	var required int
	switch {
	case *raw <= p.WetThreshold:
		next, required = Wet, p.WetSamples
	case *raw >= p.DryThreshold:
		next, required = Dry, p.DrySamples
	default:
		r.count = 0
		return r.state
	}
	if r.candidate != next {
		r.candidate = next
		r.count = 0
	}
	r.count++
	if r.count >= required {
		r.state = next
	}
	return r.state
}
