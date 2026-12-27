package main

// Omitted provenance preserves older clients without asserting a measurement.
func validSource(source string, value *float64) bool {
	switch source {
	case "":
		return true
	case "measured", "estimated":
		return value != nil
	case "unknown", "not_applicable":
		return value == nil
	}
	return false
}

func (x experiment) source(s experimentStep) string {
	if s.AppliedTarget {
		return "suggested"
	}
	// A height-derived angle depends on both physical dimensions.
	if s.Unit == "mm" && (x.Template == "EXP-02" || x.Template == "EXP-04") {
		if s.Provenance == "estimated" || x.Parameters.LengthSource == "estimated" {
			return "estimated"
		}
		if x.Parameters.LengthSource != "measured" {
			return "unspecified"
		}
	}
	return sourceLabel(s.Value, s.Provenance)
}

func sourceLabel(value *float64, source string) string {
	if source != "" {
		return source
	}
	if value == nil {
		return "not_recorded"
	}
	return "unspecified"
}

func attributed(v *float64, unit, source string) string {
	if v == nil {
		switch source {
		case "unknown":
			return "Unknown"
		case "not_applicable":
			return "Not applicable"
		default:
			return "Not recorded"
		}
	}
	text := quantityText(v, unit)
	switch source {
	case "measured":
		return text + " (measured)"
	case "estimated":
		return text + " (estimated)"
	case "suggested":
		return text + " (suggested)"
	default:
		return text + " (source unspecified)"
	}
}
