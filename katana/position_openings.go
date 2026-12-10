package katana

import (
	"math/big"
	"sort"
	"strings"
)

// Fills carry no entry price, so a close's entry and open time come from replaying the market's
// fills from a moment it was flat: after `position: none`, or before an open that a later flat point
// walks back to zero.
type katanaOpening struct {
	entry *big.Rat
	time  int64
}

func positionOpenings(fills []katanaFill) map[string]katanaOpening {
	chrono := append([]katanaFill(nil), fills...)
	sort.SliceStable(chrono, func(i, j int) bool {
		if chrono[i].Time != chrono[j].Time {
			return chrono[i].Time < chrono[j].Time
		}
		return chrono[i].Sequence < chrono[j].Sequence
	})

	starts := flatBefore(chrono)
	type state struct {
		size  *big.Rat
		entry *big.Rat
		open  int64
	}
	states := map[string]*state{}
	out := map[string]katanaOpening{}
	for _, f := range chrono {
		if starts[f.FillId] && states[f.Market] == nil {
			states[f.Market] = &state{size: new(big.Rat)}
		}
		st := states[f.Market]
		qty, qtyOK := signedFillQty(f)
		price, priceErr := parseDecimalRat(f.Price)
		if st != nil && qtyOK && priceErr == nil {
			after := new(big.Rat).Add(st.size, qty)
			switch {
			case !leavesReportedPosition(after, f):
				delete(states, f.Market)
				st = nil
			case st.size.Sign() == 0:
				st.entry, st.open = price, f.Time
			case st.size.Sign() == qty.Sign():
				held, added := new(big.Rat).Abs(st.size), new(big.Rat).Abs(qty)
				notional := new(big.Rat).Add(new(big.Rat).Mul(st.entry, held), new(big.Rat).Mul(price, added))
				st.entry = notional.Quo(notional, new(big.Rat).Add(held, added))
			default:
				if closesPosition(f) && st.entry != nil {
					out[f.FillId] = katanaOpening{entry: st.entry, time: st.open}
				}
				if after.Sign() != 0 && after.Sign() != st.size.Sign() {
					st.entry, st.open = price, f.Time
				}
			}
			if st != nil {
				st.size = after
			}
		}
		if strings.EqualFold(strings.TrimSpace(f.Position), "none") {
			states[f.Market] = &state{size: new(big.Rat)}
		}
	}
	return out
}

func flatBefore(chrono []katanaFill) map[string]bool {
	starts := map[string]bool{}
	after := map[string]*big.Rat{}
	for i := len(chrono) - 1; i >= 0; i-- {
		f := chrono[i]
		size := after[f.Market]
		delete(after, f.Market)
		if strings.EqualFold(strings.TrimSpace(f.Position), "none") {
			size = new(big.Rat)
		}
		qty, ok := signedFillQty(f)
		if size == nil || !ok || !leavesReportedPosition(size, f) {
			continue
		}
		before := new(big.Rat).Sub(size, qty)
		if before.Sign() == 0 {
			starts[f.FillId] = true
		}
		after[f.Market] = before
	}
	return starts
}
