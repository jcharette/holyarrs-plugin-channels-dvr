package importer

import (
	"math"
	"strings"
	"testing"
)

func TestParseCommercials(t *testing.T) {
	if got := ParseCommercials([]float64{10}); got != nil {
		t.Fatalf("odd single float should return nil, got %+v", got)
	}
	raw := []float64{
		300, 360, // unsorted later segment
		100, 150, // overlaps next
		140, 200,
		-5, 20, // clamps start to 0
		50, 50, // zero length skipped
		60, 40, // inverted skipped
		math.NaN(), 80, // NaN skipped
		999, // dangling odd value ignored
	}
	got := ParseCommercials(raw)
	if len(got) != 3 {
		t.Fatalf("len = %d, want 3: %+v", len(got), got)
	}
	if got[0].Start != 0 || got[0].End != 20 {
		t.Errorf("seg[0] = %+v, want {0 20}", got[0])
	}
	if got[1].Start != 100 || got[1].End != 200 {
		t.Errorf("seg[1] = %+v, want {100 200}", got[1])
	}
	if got[2].Start != 300 || got[2].End != 360 {
		t.Errorf("seg[2] = %+v, want {300 360}", got[2])
	}
	if tot := TotalCommercialSec(got); tot != 180 {
		t.Errorf("TotalCommercialSec = %v, want 180", tot)
	}
}

func TestFormatEDLAndFFMeta(t *testing.T) {
	if FormatEDL(nil) != "" || FormatFFMeta("Test", 100, nil) != "" {
		t.Fatal("expected empty output for empty commercials")
	}
	segs := []CommercialSegment{{Start: 60.5, End: 120.25}, {Start: 300, End: 360}}
	edl := FormatEDL(segs)
	wantEDL := "60.50\t120.25\t0\n300.00\t360.00\t0\n"
	if edl != wantEDL {
		t.Fatalf("edl = %q, want %q", edl, wantEDL)
	}

	ff := FormatFFMeta("Show; #1 = Ep", 420, segs)
	for _, needle := range []string{
		";FFMETADATA1",
		`title=Show\; \#1 \= Ep`,
		"START=0\nEND=60500\ntitle=Program 1",
		"START=60500\nEND=120250\ntitle=Commercial 1",
		"START=120250\nEND=300000\ntitle=Program 2",
		"START=300000\nEND=360000\ntitle=Commercial 2",
		"START=360000\nEND=420000\ntitle=Program 3",
	} {
		if !strings.Contains(ff, needle) {
			t.Errorf("ffmeta missing %q:\n%s", needle, ff)
		}
	}
}
