// Package billing contains the pure «Лимит» (Ł / LMT) charging formula.
// No storage, HTTP or Telegram dependencies: callers load usage and costs,
// pass them in, and persist the resulting integer amounts.
package billing

import (
	"fmt"
	"math/big"
)

// Formula is configured by the administrator in basis points (1/10000).
// Weights must sum to 10000. Markup is applied to common server expenses:
// B = C * (1 + MarkupBPS/10000).
type Formula struct {
	ProfileShareBPS int `json:"profile_share_bps"`
	ServerShareBPS  int `json:"server_share_bps"`
	TrafficShareBPS int `json:"traffic_share_bps"`
	MarkupBPS       int `json:"markup_bps"`
}

// DefaultFormula matches the avari-cluster model: 37.5% profiles, 37.5%
// servers, 25% traffic, 50% markup.
func DefaultFormula() Formula {
	return Formula{ProfileShareBPS: 3750, ServerShareBPS: 3750, TrafficShareBPS: 2500, MarkupBPS: 5000}
}

func (f Formula) Validate() error {
	if f.ProfileShareBPS < 0 || f.ServerShareBPS < 0 || f.TrafficShareBPS < 0 {
		return fmt.Errorf("shares must be non-negative")
	}
	if f.ProfileShareBPS+f.ServerShareBPS+f.TrafficShareBPS != 10000 {
		return fmt.Errorf("share weights must sum to 10000 basis points")
	}
	if f.MarkupBPS < 0 || f.MarkupBPS > 100000 {
		return fmt.Errorf("markup must be between 0 and 1000%%")
	}
	return nil
}

// Usage is a user's traffic per profile in bytes for the billing window.
type Usage struct {
	Profiles map[string]int64
}

func (u Usage) profilesWithTraffic() int {
	n := 0
	for _, b := range u.Profiles {
		if b > 0 {
			n++
		}
	}
	return n
}

func (u Usage) totalBytes() int64 {
	var t int64
	for _, b := range u.Profiles {
		if b > 0 {
			t += b
		}
	}
	return t
}

// Charge is one user's amount for a billing window. Amounts are whole Ł.
type Charge struct {
	UserID              string `json:"user_id"`
	MonthlyAmountLMT    int64  `json:"monthly_amount_lmt"`
	ProfilesWithTraffic int    `json:"profiles_with_traffic"`
	TrafficBytes        int64  `json:"traffic_bytes"`
}

// Calculate distributes the monthly budget among payers. If there are no
// profiles with traffic (P=0) or no traffic (T=0), the corresponding share is
// split equally among payers. Each user's final amount is rounded half-up to a
// whole Ł; the owner absorbs any rounding difference.
func Calculate(monthlyCostLMT int64, f Formula, payers []string, usage map[string]Usage) ([]Charge, error) {
	if err := f.Validate(); err != nil {
		return nil, err
	}
	if monthlyCostLMT < 0 {
		return nil, fmt.Errorf("monthly cost must be non-negative")
	}
	if len(payers) == 0 {
		return nil, nil
	}
	seen := map[string]bool{}
	clean := make([]string, 0, len(payers))
	for _, id := range payers {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		clean = append(clean, id)
	}
	if len(clean) == 0 {
		return nil, nil
	}
	var totalProfiles int64
	var totalTraffic int64
	for _, id := range clean {
		u := usage[id]
		totalProfiles += int64(u.profilesWithTraffic())
		totalTraffic += u.totalBytes()
	}

	budget := new(big.Rat).SetFrac64(monthlyCostLMT*int64(10000+f.MarkupBPS), 10000)
	n := int64(len(clean))
	out := make([]Charge, 0, len(clean))
	for _, id := range clean {
		u := usage[id]
		p := int64(u.profilesWithTraffic())
		t := u.totalBytes()

		frac := new(big.Rat)
		addWeighted := func(weightBPS int, numerator, denominator int64) {
			if weightBPS == 0 || numerator == 0 || denominator == 0 {
				return
			}
			part := new(big.Rat).SetFrac(
				new(big.Int).Mul(big.NewInt(int64(weightBPS)), big.NewInt(numerator)),
				new(big.Int).Mul(big.NewInt(10000), big.NewInt(denominator)),
			)
			frac.Add(frac, part)
		}
		if totalProfiles == 0 {
			addWeighted(f.ProfileShareBPS, 1, n)
		} else {
			addWeighted(f.ProfileShareBPS, p, totalProfiles)
		}
		addWeighted(f.ServerShareBPS, 1, n)
		if totalTraffic == 0 {
			addWeighted(f.TrafficShareBPS, 1, n)
		} else {
			addWeighted(f.TrafficShareBPS, t, totalTraffic)
		}
		amountRat := new(big.Rat).Mul(budget, frac)
		out = append(out, Charge{
			UserID:              id,
			MonthlyAmountLMT:    roundHalfUp(amountRat),
			ProfilesWithTraffic: int(p),
			TrafficBytes:        t,
		})
	}
	return out, nil
}

// ProjectUsage scales profile traffic linearly from numDays observed to the
// full month. It is used only for the informational 20th-day estimate.
func ProjectUsage(usage Usage, numDays, daysInMonth int) Usage {
	if numDays <= 0 || daysInMonth <= 0 || numDays >= daysInMonth {
		return usage
	}
	out := Usage{Profiles: map[string]int64{}}
	for profile, bytes := range usage.Profiles {
		if bytes <= 0 {
			continue
		}
		out.Profiles[profile] = (bytes*int64(daysInMonth) + int64(numDays)/2) / int64(numDays)
	}
	return out
}

func roundHalfUp(r *big.Rat) int64 {
	if r.Sign() <= 0 {
		return 0
	}
	// floor(r + 1/2) = (2*num + den) / (2*den)
	num := new(big.Int).Mul(r.Num(), big.NewInt(2))
	num.Add(num, r.Denom())
	den := new(big.Int).Mul(r.Denom(), big.NewInt(2))
	q := new(big.Int).Quo(num, den)
	return q.Int64()
}
