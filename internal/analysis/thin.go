package analysis

import (
	"sort"
	"time"
)

// Thin cuts each long energy series, and the skew series, to at most a few points per slot of
// [from, to) split into buckets slots: each slot keeps its first point and the points holding
// the min and max of each value, so spikes and dips survive. A series with no more than
// buckets points is left as it is. Run it after Detect: the rules need every point.
func Thin(t Tracks, from, to time.Time, buckets int) Tracks {
	slot := func(at time.Time) int {
		span := to.Sub(from)
		if span <= 0 {
			return 0
		}
		i := int(float64(at.Sub(from)) / float64(span) * float64(buckets))
		return min(max(i, 0), buckets-1)
	}

	type key struct{ conn, tx int }
	series := map[key][]int{}
	for i, p := range t.Energy {
		k := key{p.Connector, p.TxID}
		series[k] = append(series[k], i)
	}
	keepE := map[int]bool{}
	for _, idx := range series {
		if len(idx) <= buckets {
			for _, i := range idx {
				keepE[i] = true
			}
			continue
		}
		kwh := func(i int) (float64, bool) {
			if v := t.Energy[i].KWh; v != nil {
				return *v, true
			}
			return 0, false
		}
		kw := func(i int) (float64, bool) {
			if v := t.Energy[i].KW; v != nil {
				return *v, true
			}
			return 0, false
		}
		pick(idx, func(i int) int { return slot(t.Energy[i].At) }, keepE, kwh, kw)
	}

	out := t
	if len(keepE) < len(t.Energy) {
		out.Energy = keep(t.Energy, keepE)
	}
	if len(t.Skew) > buckets {
		idx := make([]int, len(t.Skew))
		for i := range idx {
			idx[i] = i
		}
		keepS := map[int]bool{}
		pick(idx, func(i int) int { return slot(t.Skew[i].At) }, keepS,
			func(i int) (float64, bool) { return t.Skew[i].Seconds, true })
		out.Skew = keep(t.Skew, keepS)
	}
	return out
}

// pick marks, per slot, the first index and the indexes of each value's min and max.
func pick(idx []int, slotOf func(int) int, kept map[int]bool, values ...func(int) (float64, bool)) {
	type ext struct {
		lo, hi   int
		loV, hiV float64
		seen     bool
	}
	first := map[int]int{}
	exts := make([]map[int]*ext, len(values))
	for v := range values {
		exts[v] = map[int]*ext{}
	}
	for _, i := range idx {
		s := slotOf(i)
		if _, ok := first[s]; !ok {
			first[s] = i
		}
		for v, get := range values {
			x, ok := get(i)
			if !ok {
				continue
			}
			e := exts[v][s]
			if e == nil {
				exts[v][s] = &ext{lo: i, hi: i, loV: x, hiV: x, seen: true}
				continue
			}
			if x < e.loV {
				e.lo, e.loV = i, x
			}
			if x > e.hiV {
				e.hi, e.hiV = i, x
			}
		}
	}
	for _, i := range first {
		kept[i] = true
	}
	for _, m := range exts {
		for _, e := range m {
			kept[e.lo], kept[e.hi] = true, true
		}
	}
}

// keep returns the marked elements in their original order.
func keep[T any](all []T, kept map[int]bool) []T {
	idx := make([]int, 0, len(kept))
	for i := range kept {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	out := make([]T, 0, len(idx))
	for _, i := range idx {
		out = append(out, all[i])
	}
	return out
}
