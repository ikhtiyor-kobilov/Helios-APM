package model

import "testing"

func TestVitalsRate(t *testing.T) {
	v := Vitals{LCP: 2400, INP: 350, CLS: 0.3}
	v.Rate()
	if v.Ratings["lcp"] != VitalGood || v.Ratings["inp"] != VitalMeh || v.Ratings["cls"] != VitalPoor {
		t.Fatalf("ratings = %v", v.Ratings)
	}
	if _, ok := v.Ratings["fcp"]; ok {
		t.Fatal("a vital nobody reported was graded")
	}
}
