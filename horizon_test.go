package main

import (
	"math"
	"testing"
)

// funcSampler adapts a function to the heightSampler interface.
type funcSampler func(lat, lon float64) float64

func (f funcSampler) Sample(lat, lon float64) float64 { return f(lat, lon) }

// destPoint moves distance s at azimuth az from (lat0,lon0) on the sphere
// of radius R — the same direct geodesic the marcher uses.
func destPoint(lat0, lon0, azDeg, s, R float64) (lat, lon float64) {
	psi := s / R
	sinP0, cosP0 := math.Sincos(lat0 * dtr)
	sinA, cosA := math.Sincos(azDeg * dtr)
	sinPsi, cosPsi := math.Sincos(psi)
	sinP := sinP0*cosPsi + cosP0*sinPsi*cosA
	lat = math.Asin(sinP) / dtr
	lon = lon0 + math.Atan2(sinA*sinPsi*cosP0, cosPsi-sinP0*sinP)/dtr
	return lat, lon
}

// heightAtEl inverts the exact elevation formula: the terrain height at
// ground distance s that appears at elevation angle el for observer
// height h0 with effective radius Re.
func heightAtEl(el, s, h0, Re float64) float64 {
	psiE := s / Re
	return (Re+h0)/(math.Cos(psiE)-math.Tan(el)*math.Sin(psiE)) - Re
}

const obsLat, obsLon = 46.0, 8.0

// checkRayInvariant asserts crests along one column are strictly
// increasing in both distance and elevation.
func checkRayInvariant(t *testing.T, cs []crest) {
	t.Helper()
	for i := 1; i < len(cs); i++ {
		if cs[i].s <= cs[i-1].s || cs[i].el <= cs[i-1].el {
			t.Fatalf("ray invariant violated: %+v then %+v", cs[i-1], cs[i])
		}
	}
}

func TestFlatPlaneDip(t *testing.T) {
	flat := funcSampler(func(lat, lon float64) float64 { return 0 })
	R := gaussianRadius(obsLat)
	for _, k := range []float64{0, 0.13} {
		p := &horizonParams{lat: obsLat, lon: obsLon, h0: 1000,
			dir: 90, fov: 1, azstep: 0.05, rangeM: 300e3, k: k, minStep: 30}
		ridges := horizon(flat, p)
		if len(ridges) != 1 {
			t.Fatalf("k=%g: flat plane: %d ridges, want 1", k, len(ridges))
		}
		if n := len(ridges[0].crests); n != 21 {
			t.Fatalf("k=%g: %d crests, want 21", k, n)
		}
		wantDip := -math.Acos(R/(1-k)/(R/(1-k)+1000)) / dtr
		for _, c := range ridges[0].crests {
			if math.Abs(c.el-wantDip) > 0.01 {
				t.Errorf("k=%g az %.2f: dip %.4f°, want %.4f°", k, c.az, c.el, wantDip)
			}
		}
	}
	// dip must shrink by ~sqrt(1-k) with refraction
	p0 := &horizonParams{lat: obsLat, lon: obsLon, h0: 1000,
		dir: 90, fov: 0.1, azstep: 0.1, rangeM: 300e3, minStep: 30}
	d0 := horizon(flat, p0)[0].crests[0].el
	p0.k = 0.13
	d13 := horizon(flat, p0)[0].crests[0].el
	if r := d13 / d0; math.Abs(r-math.Sqrt(1-0.13)) > 0.01 {
		t.Errorf("dip ratio %.4f, want %.4f", r, math.Sqrt(1-0.13))
	}
}

func TestConeTwoLayers(t *testing.T) {
	const D, H, slope, h0 = 10e3, 800.0, 0.2, 100.0
	R := gaussianRadius(obsLat)
	apexLat, apexLon := destPoint(obsLat, obsLon, 0, D, R)
	cone := funcSampler(func(lat, lon float64) float64 {
		d := sphereDist(lat, lon, apexLat, apexLon, R)
		return math.Max(0, H-d*slope)
	})
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 0, fov: 60, azstep: 0.05, rangeM: 100e3, minStep: 30}

	// center column: the apex fully occludes the plane behind: one crest,
	// elevation and distance analytic
	center := marchRay(cone, p, 0)
	checkRayInvariant(t, center)
	if len(center) != 1 {
		t.Fatalf("center ray: %d crests, want 1: %+v", len(center), center)
	}
	Reff := R // k = 0
	wantEl := math.Atan((H-h0)/D-D/(2*Reff)) / dtr
	if math.Abs(center[0].el-wantEl) > 0.02 || math.Abs(center[0].s-D) > 100 || math.Abs(center[0].h-H) > 25 {
		t.Errorf("apex crest %+v, want el %.3f° s %.0f h %.0f", center[0], wantEl, D, H)
	}

	// grazing flank column: a low cone bump, then the plane skyline
	// behind it — two layers, increasing elevation along the ray
	flank := marchRay(cone, p, 23)
	checkRayInvariant(t, flank)
	if len(flank) != 2 {
		t.Fatalf("flank ray: %d crests, want 2: %+v", len(flank), flank)
	}
	if flank[0].h <= 0 || flank[0].h > 60 || flank[0].s < 8e3 || flank[0].s > 10.5e3 {
		t.Errorf("flank bump crest %+v", flank[0])
	}
	dip := -math.Sqrt(2*h0/R) / dtr
	if math.Abs(flank[1].el-dip) > 0.02 {
		t.Errorf("flank skyline el %.4f°, want %.4f°", flank[1].el, dip)
	}

	// painter's order: ridges sorted far to near
	ridges := horizon(cone, p)
	for i := 1; i < len(ridges); i++ {
		if ridges[i].meanS > ridges[i-1].meanS {
			t.Fatalf("ridges not sorted far to near")
		}
	}
}

// wallSampler returns a circularly symmetric terrain: walls of height h
// over given distance intervals from the observer.
func wallSampler(R float64, walls []struct{ from, to, h float64 }) funcSampler {
	return func(lat, lon float64) float64 {
		d := sphereDist(lat, lon, obsLat, obsLon, R)
		for _, w := range walls {
			if d >= w.from && d < w.to {
				return w.h
			}
		}
		return 0
	}
}

func TestTwoRidgesOcclusion(t *testing.T) {
	const D1, W1, H1 = 5e3, 400.0, 500.0
	const D2, W2 = 20e3, 400.0
	const h0 = 50.0
	R := gaussianRadius(obsLat)
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 180, fov: 0.2, azstep: 0.1, rangeM: 100e3, minStep: 30}

	near := func(h2 float64) []crest {
		dem := wallSampler(R, []struct{ from, to, h float64 }{
			{D1 - W1/2, D1 + W1/2, H1}, {D2 - W2/2, D2 + W2/2, h2}})
		cs := marchRay(dem, p, 180)
		checkRayInvariant(t, cs)
		return cs
	}

	// with a low far ridge: fully occluded, only the near wall's crest
	base := near(100)
	if len(base) != 1 {
		t.Fatalf("low far ridge: %d crests, want 1: %+v", len(base), base)
	}
	el1 := base[0].el * dtr

	// crossover height: the far ridge's leading edge just reaches the
	// near wall's crest sightline
	h2x := heightAtEl(el1, D2-W2/2, h0, R)
	if cs := near(h2x - 20); len(cs) != 1 {
		t.Errorf("far ridge 20 m below crossover: %d crests, want 1: %+v", len(cs), cs)
	}
	cs := near(h2x + 20)
	if len(cs) != 2 {
		t.Fatalf("far ridge 20 m above crossover: %d crests, want 2: %+v", len(cs), cs)
	}
	if math.Abs(cs[1].s-(D2-W2/2)) > 100 {
		t.Errorf("far crest at %.0f m, want ~%.0f", cs[1].s, D2-W2/2)
	}
}

func TestTowerNegativeCrests(t *testing.T) {
	const h0, D, W, H = 500.0, 5e3, 400.0, 100.0
	R := gaussianRadius(obsLat)
	dem := wallSampler(R, []struct{ from, to, h float64 }{{D - W/2, D + W/2, H}})
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 0, fov: 0.2, azstep: 0.1, rangeM: 100e3, minStep: 30}
	cs := marchRay(dem, p, 0)
	checkRayInvariant(t, cs)
	if len(cs) != 2 {
		t.Fatalf("%d crests, want 2 (ridge below observer, then skyline): %+v", len(cs), cs)
	}
	// seen from above, the silhouette edge of a flat-topped wall is its
	// far edge (elevation increases along the visible top surface)
	wantEl := math.Atan((H-h0)/(D+W/2)-(D+W/2)/(2*R)) / dtr
	if math.Abs(cs[0].el-wantEl) > 0.05 || cs[0].el >= 0 {
		t.Errorf("ridge crest el %.3f°, want %.3f° (negative)", cs[0].el, wantEl)
	}
	if cs[1].el >= 0 {
		t.Errorf("skyline el %.3f°, want negative", cs[1].el)
	}
}

func TestSegmentationAzimuthGap(t *testing.T) {
	const D, W, H, h0 = 10e3, 400.0, 800.0, 100.0
	R := gaussianRadius(obsLat)
	dem := funcSampler(func(lat, lon float64) float64 {
		d := sphereDist(lat, lon, obsLat, obsLon, R)
		az := obsAz(obsLat, obsLon, lat, lon)
		if d >= D-W/2 && d < D+W/2 && ((az >= 10 && az <= 20) || (az >= 30 && az <= 40)) {
			return H
		}
		return 0
	})
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 25, fov: 50, azstep: 0.05, rangeM: 100e3, minStep: 30}
	nwall := 0
	for _, r := range horizon(dem, p) {
		if r.meanS < 15e3 {
			nwall++
		}
	}
	if nwall != 2 {
		t.Errorf("azimuth gap: %d wall segments, want 2", nwall)
	}
}

func TestSegmentationDistanceJump(t *testing.T) {
	const W, H, h0 = 400.0, 800.0, 100.0
	R := gaussianRadius(obsLat)
	dem := funcSampler(func(lat, lon float64) float64 {
		d := sphereDist(lat, lon, obsLat, obsLon, R)
		az := obsAz(obsLat, obsLon, lat, lon)
		D := 10e3
		if az >= 25 && az < 90 {
			D = 13e3 // > 10% relative step at the az 25 seam
		}
		if d >= D-W/2 && d < D+W/2 && az >= 10 && az <= 40 {
			return H
		}
		return 0
	})
	p := &horizonParams{lat: obsLat, lon: obsLon, h0: h0,
		dir: 25, fov: 50, azstep: 0.05, rangeM: 100e3, minStep: 30}
	nwall := 0
	for _, r := range horizon(dem, p) {
		if r.meanS < 20e3 {
			nwall++
		}
	}
	if nwall != 2 {
		t.Errorf("distance jump: %d wall segments, want 2", nwall)
	}
}
