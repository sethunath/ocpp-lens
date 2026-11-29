package analysis

import "testing"

// TestSampleMatrix pins what each real incident must and must not show. Rules left out of a
// row are covered by the golden timelines, not asserted here.
func TestSampleMatrix(t *testing.T) {
	all := []Rule{RuleNoResponse, RuleRefused, RuleMeterBack, RuleTxNoStop, RuleClockSkew, RuleHeartbeatGap, RuleBootLoop, RuleStatusStuck, RuleStopLost}
	cases := []struct {
		station  string
		fire, no []Rule
	}{
		{"CP-CLEAN-SESSION", nil, all},
		{"CP-CLOCK-SKEW", []Rule{RuleClockSkew}, []Rule{RuleRefused, RuleBootLoop, RuleMeterBack}},
		{"CP-ORPHAN-STOP", []Rule{RuleRefused, RuleClockSkew, RuleStopLost}, []Rule{RuleBootLoop}},
		{"CP-STOP-REPLAY", []Rule{RuleRefused, RuleClockSkew, RuleMeterBack}, []Rule{RuleBootLoop}},
		{"CP-RECONNECT-LOOP", []Rule{RuleBootLoop}, []Rule{RuleRefused}},
	}
	for _, c := range cases {
		t.Run(c.station, func(t *testing.T) {
			got := map[Rule]int{}
			for _, a := range detect(sample(t, c.station)) {
				got[a.Rule]++
			}
			for _, r := range c.fire {
				if got[r] == 0 {
					t.Errorf("%s must fire", r)
				}
			}
			for _, r := range c.no {
				if got[r] != 0 {
					t.Errorf("%s fired %d times", r, got[r])
				}
			}
			t.Logf("%v", got)
		})
	}
}
