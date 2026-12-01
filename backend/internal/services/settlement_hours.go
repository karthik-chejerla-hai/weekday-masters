package services

import (
	"fmt"
	"slices"

	"github.com/google/uuid"
	"github.com/weekday-masters/backend/internal/models"
	"github.com/weekday-masters/backend/internal/services/money"
)

// Each band starts a new slot. A fractional final slot carries only its
// duration's court cost and its proportion of the counted shuttle value.
func (s *SettlementService) costHours(id uuid.UUID, r rates, input []LineInput, stock money.Stock) (*SettlementPreview, []int64, error) {
	p := &SettlementPreview{Bands: map[string]*BandView{}}
	var weights []int
	var keys []uuid.UUID
	var groups []string
	baseSlots := 0
	for _, group := range []struct {
		name     string
		duration float64
		rate     int64
	}{{"base", r.baseHours, r.baseRateCents}, {"extra", r.extraHours, r.extraRateCents}} {
		duration := models.HourHundredths(group.duration)
		if duration == 0 {
			continue
		}
		p.Bands[group.name] = &BandView{Hours: group.duration}
		for elapsed := 0; elapsed < duration; elapsed += 100 {
			length := min(100, duration-elapsed)
			hours := float64(length) / 100
			units := int(float64(elapsed+length)/100*r.shuttlesPerHour) - int(float64(elapsed)/100*r.shuttlesPerHour)
			p.HourBands = append(p.HourBands, BandView{Hours: hours, CourtCents: models.CountedCourtCents(hours, group.rate), ShuttleUnits: units})
			weights = append(weights, length)
			keys = append(keys, uuid.NewSHA1(id, []byte(fmt.Sprintf("hour-%d", len(weights)))))
			groups = append(groups, group.name)
			if group.name == "base" {
				baseSlots++
			}
		}
	}
	lines, err := hourlyAttendance(input, baseSlots, len(groups))
	if err != nil {
		return nil, nil, err
	}
	units := r.baseShuttles() + r.extraShuttles()
	if r.actualShuttles != nil {
		units = *r.actualShuttles
		if units < 0 || units > 200 {
			return nil, nil, ErrNotSettleable("Enter a shuttle count from 0 to 200.")
		}
	}
	value, after, err := stock.Consume(units)
	if err != nil {
		return nil, nil, wrapStockShortfall(err, units, stock.Units)
	}
	if err := allocateHourShuttles(p.HourBands, keys, weights, id, units, value, r.actualShuttles != nil); err != nil {
		return nil, nil, err
	}
	amounts := make([]int64, len(lines))
	for i := range p.HourBands {
		h := &p.HourBands[i]
		present := func(line LineInput) bool { return slices.Contains(line.HoursPlayed, i+1) }
		h.Heads = countHeads(lines, present)
		if len(lines) > 0 && h.Heads == 0 {
			return nil, nil, ErrNotSettleable(fmt.Sprintf("Select at least one player for hour %d.", i+1))
		}
		h.TotalCents = h.CourtCents + h.ShuttleCents
		shares, err := splitBand(keys[i], h.TotalCents, lines, present)
		if err != nil {
			return nil, nil, err
		}
		for _, share := range shares {
			amounts[share.lineIndex] += share.amount
		}
		band := p.Bands[groups[i]]
		band.ShuttleUnits += h.ShuttleUnits
		band.ShuttleCents += h.ShuttleCents
		band.CourtCents += h.CourtCents
		band.TotalCents += h.TotalCents
		p.Totals.CourtCents += h.CourtCents
	}
	p.Bands["base"].Heads = countHeads(lines, func(l LineInput) bool { return l.InBase })
	if extra := p.Bands["extra"]; extra != nil {
		extra.Heads = countHeads(lines, func(l LineInput) bool { return l.InExtra })
	}
	p.Totals.ShuttleCents = value
	p.Totals.ShuttleUnits = units
	p.StockAfter = StockView{Units: after.Units, AmountCents: after.ValueCents}
	return s.finishCost(id, r, p, lines, amounts)
}

// hourlyAttendance also expands RSVP defaults and lines from older clients.
func hourlyAttendance(input []LineInput, baseSlots, slots int) ([]LineInput, error) {
	lines := slices.Clone(input)
	for i := range lines {
		line := &lines[i]
		if line.HoursPlayed == nil {
			for j := 0; j < slots; j++ {
				if (j < baseSlots && line.InBase) || (j >= baseSlots && line.InExtra) {
					line.HoursPlayed = append(line.HoursPlayed, j+1)
				}
			}
		} else {
			line.HoursPlayed = slices.Clone(line.HoursPlayed)
			slices.Sort(line.HoursPlayed)
		}
		line.InBase, line.InExtra = false, false
		for j, h := range line.HoursPlayed {
			if h < 1 || h > slots || (j > 0 && line.HoursPlayed[j-1] == h) {
				return nil, ErrNotSettleable("Select each played hour once, within the session.")
			}
			if h <= baseSlots {
				line.InBase = true
			} else {
				line.InExtra = true
			}
		}
	}
	if err := validateLines(lines, slots > baseSlots); err != nil {
		return nil, err
	}
	return lines, nil
}

// Counted shuttles have one physical stock movement. Allocate their value
// by duration, even when there are fewer shuttles than hours. Estimated
// shuttles instead carry value only in the slots that used them.
func allocateHourShuttles(hours []BandView, keys []uuid.UUID, durations []int, id uuid.UUID, units int, value int64, counted bool) error {
	if units == 0 {
		for i := range hours {
			hours[i].ShuttleUnits = 0
		}
		return nil
	}
	var allocationKeys []uuid.UUID
	var weights, indices []int
	for i, hour := range hours {
		weight := hour.ShuttleUnits
		if counted {
			weight = durations[i]
		}
		if weight > 0 {
			allocationKeys = append(allocationKeys, keys[i])
			weights = append(weights, weight)
			indices = append(indices, i)
		}
	}
	shares, err := money.SplitByWeights(value, allocationKeys, weights, id)
	if err != nil {
		return err
	}
	for j, i := range indices {
		hours[i].ShuttleCents = shares[j].AmountCents
	}
	if counted {
		counts, err := money.SplitByWeights(int64(units), keys, durations, id)
		if err != nil {
			return err
		}
		for i := range hours {
			hours[i].ShuttleUnits = int(counts[i].AmountCents)
		}
	}
	return nil
}
