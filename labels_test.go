package main

import (
	"math"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

// coneField builds three steep narrow cones (base half-angle < 1.5° as
// seen from the observer) over a flat plane, plus the horizonParams to
// march them.
func coneField(t *testing.T) (heightSampler, *horizonParams, []peak) {
	const D, slope, h0 = 10e3, 4.0, 100.0
	R := gaussianRadius(obsLat)
	type c struct {
		az, H float64
		name  string
	}
	cones := []c{{10, 900, "Alpha"}, {20, 700, "Beta"}, {30, 500, "Gamma"}}
	var apexes [][2]float64
	for _, cn := range cones {
		la, lo := destPoint(obsLat, obsLon, cn.az, D, R)
		apexes = append(apexes, [2]float64{la, lo})
	}
	dem := funcSampler(func(lat, lon float64) float64 {
		h := 0.0
		for i, cn := range cones {
			d := sphereDist(lat, lon, apexes[i][0], apexes[i][1], R)
			h = math.Max(h, cn.H-d*slope)
		}
		return h
	})
	// minStep 5 m: at 10 km a 30 m radial step would miss up to 60 m of
	// the slope-4 cone flank — 0.3° of elevation, blowing the match
	// tolerance
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 25, fov: 50, azstep: 0.05, rangeM: 100e3, minStep: 5}
	var peaks []peak
	for i, cn := range cones {
		peaks = append(peaks, peak{cn.name, apexes[i][0], apexes[i][1], cn.H})
	}
	// a fourth peak hidden behind Alpha: same azimuth, farther, lower
	// sightline than Alpha's crest
	la, lo := destPoint(obsLat, obsLon, 10, 20e3, R)
	peaks = append(peaks, peak{"Hidden", la, lo, 800})
	return dem, p, peaks
}

func TestMatchPeaks(t *testing.T) {
	dem, p, peaks := coneField(t)
	cols, _ := marchAll(dem, p)
	labels := matchPeaks(peaks, cols, p)
	if len(labels) != 3 {
		t.Fatalf("%d labels, want 3 (occluded peak dropped): %+v", len(labels), labels)
	}
	// ranked by prominence: Alpha (900) > Beta (700) > Gamma (500)
	for i, want := range []string{"Alpha", "Beta", "Gamma"} {
		if labels[i].name != want {
			t.Errorf("rank %d: %s, want %s", i, labels[i].name, want)
		}
	}
	for _, l := range labels {
		if math.Abs(l.s-10e3) > 100 {
			t.Errorf("%s matched at s=%.0f, want ~10000", l.name, l.s)
		}
	}
}

func TestLoadPeaksAndPlacement(t *testing.T) {
	dem, p, peaks := coneField(t)

	// exercise the TSV loader with the same peaks plus a colliding
	// near-duplicate of Beta (within distance/elevation tolerance of the
	// same crest, so its label rectangle overlaps Beta's)
	R := gaussianRadius(obsLat)
	la, lo := destPoint(obsLat, obsLon, 20, 10e3-30, R)
	tsv := "# name\tlat\tlon\telev\n"
	for _, pk := range append(peaks, peak{"Beta Twin", la, lo, 690}) {
		tsv += pk.name + "\t" +
			f(pk.lat) + "\t" + f(pk.lon) + "\t" + f(pk.elev) + "\n"
	}
	path := filepath.Join(t.TempDir(), "peaks.tsv")
	if err := os.WriteFile(path, []byte(tsv), 0o644); err != nil {
		t.Fatal(err)
	}
	loaded, err := loadPeaks(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded) != 5 {
		t.Fatalf("loaded %d peaks, want 5", len(loaded))
	}

	cols, _ := marchAll(dem, p)
	labels := matchPeaks(loaded, cols, p)
	if len(labels) != 4 {
		t.Fatalf("%d labels, want 4 (twin matches too): %+v", len(labels), labels)
	}

	rp := &renderParams{az0: 0, fov: 50, azstep: 0.05, pxperdeg: 20, rangeM: 100e3}
	placed := placeLabels(labels, rp, 6.0, 12)
	if len(placed) != 3 {
		t.Fatalf("%d labels placed, want 3 (collision dropped): %+v", len(placed), placed)
	}
	names := map[string]bool{}
	for _, pl := range placed {
		names[pl.name] = true
	}
	if !names["Alpha"] || !names["Beta"] || !names["Gamma"] || names["Beta Twin"] {
		t.Errorf("placed set wrong: %v", names)
	}

	// hard cap: -maxlabels 1 over a 50° window keeps only the top rank
	if capped := placeLabels(labels, rp, 6.0, 1); len(capped) != 1 || capped[0].name != "Alpha" {
		t.Errorf("cap: got %+v, want just Alpha", capped)
	}
}

func f(v float64) string { return strconv.FormatFloat(v, 'f', -1, 64) }
