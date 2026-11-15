package scoring

import "math"

// Policy is frozen when a campaign opens. Omitted policies retain fixed scoring.
type Policy struct {
	Mode           string `json:"mode"`
	MinimumPercent int    `json:"minimum_percent"`
	HalfLifeTeams  int    `json:"half_life_teams"`
}

func (p Policy) Normalize() (Policy, error) {
	if p.Mode == "" {
		p.Mode = "fixed"
	}
	switch p.Mode {
	case "fixed":
		if p.MinimumPercent != 0 || p.HalfLifeTeams != 0 {
			return Policy{}, ErrInvalidEvent
		}
	case "locked_exponential":
		if p.MinimumPercent < 0 || p.MinimumPercent > 100 || p.HalfLifeTeams < 1 || p.HalfLifeTeams > 1000000 {
			return Policy{}, ErrInvalidEvent
		}
	default:
		return Policy{}, ErrInvalidEvent
	}
	return p, nil
}
func (p Policy) Award(base, prior int) (Award, error) {
	p, err := p.Normalize()
	if err != nil || base < 0 || base > math.MaxInt32 || prior < 0 {
		return Award{}, ErrInvalidEvent
	}
	if p.Mode == "fixed" || prior == 0 {
		return Award{Score: base}, nil
	}
	floor := float64(base) * float64(p.MinimumPercent) / 100
	value := floor + (float64(base)-floor)*math.Exp2(-float64(prior)/float64(p.HalfLifeTeams))
	return Award{Score: int(math.Round(value))}, nil
}
