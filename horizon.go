package main

import (
	"math"
	"sort"
)

const dtr = math.Pi / 180

// heightSampler is the DEM interface the ray marcher needs; tests provide
// synthetic in-memory implementations.
type heightSampler interface {
	Sample(lat, lon float64) float64 // meters, NaN outside coverage
}

// gaussianRadius returns the Gaussian radius of curvature sqrt(M·N) of
// the WGS-84 ellipsoid at latitude deg degrees.
func gaussianRadius(latDeg float64) float64 {
	const a, e2 = 6378137.0, 0.00669437999014
	s := math.Sin(latDeg * dtr)
	return a * math.Sqrt(1-e2) / (1 - e2*s*s)
}

// sphereDist is the haversine distance between two points on the sphere
// of radius R.
func sphereDist(lat1, lon1, lat2, lon2, R float64) float64 {
	sdp := math.Sin((lat2 - lat1) / 2 * dtr)
	sdl := math.Sin((lon2 - lon1) / 2 * dtr)
	a := sdp*sdp + math.Cos(lat1*dtr)*math.Cos(lat2*dtr)*sdl*sdl
	return 2 * R * math.Asin(math.Sqrt(a))
}

// obsAz is the initial azimuth (degrees, 0..360) from (lat0,lon0) to
// (lat,lon).
func obsAz(lat0, lon0, lat, lon float64) float64 {
	dl := (lon - lon0) * dtr
	y := math.Sin(dl) * math.Cos(lat*dtr)
	x := math.Cos(lat0*dtr)*math.Sin(lat*dtr) - math.Sin(lat0*dtr)*math.Cos(lat*dtr)*math.Cos(dl)
	return math.Mod(math.Atan2(y, x)/dtr+360, 360)
}

// A crest is the last visible sample of a visibility run along one ray:
// a silhouette edge at that azimuth. The final crest of a ray is the
// skyline.
type crest struct {
	az, el float64 // degrees
	s      float64 // ground distance, meters
	h      float64 // terrain height, meters
}

// A ridge is a chain of crests from adjacent azimuth columns belonging
// to one continuously visible ridge line.
type ridge struct {
	crests []crest // in azimuth order
	meanS  float64
}

type horizonParams struct {
	lat, lon float64 // observer, degrees
	h0       float64 // observer height AMSL, meters
	dir, fov float64 // window center and full width, degrees
	azstep   float64 // degrees
	rangeM   float64 // max ray distance, meters
	k        float64 // refraction coefficient
	minStep  float64 // finest DEM resolution, meters
	matchRes float64 // coarsest DEM resolution, for peak matching
	// (0: fall back to minStep)
}

// segmentation thresholds (README §2.3)
const (
	maxRelDs = 0.10 // relative distance step between linked crests
	maxDEl   = 0.5  // degrees elevation step between linked crests
)

// horizon marches all rays and returns the visible ridges, sorted far to
// near (painter's order), plus the per-column crest lists in window order.
func horizon(dem heightSampler, p *horizonParams) []ridge {
	cols, wrap := marchAll(dem, p)
	return segmentRidges(cols, wrap)
}

// marchAll returns the crest list per azimuth column across the window.
// wrap reports that the first and last column are adjacent (full circle).
func marchAll(dem heightSampler, p *horizonParams) ([][]crest, bool) {
	wrap := p.fov >= 360
	n := int(math.Round(p.fov / p.azstep))
	az0 := p.dir - p.fov/2
	if !wrap {
		n++ // inclusive of both window edges
	}
	cols := make([][]crest, n)
	for i := range cols {
		az := az0 + float64(i)*p.azstep
		cols[i] = marchRay(dem, p, az)
	}
	return cols, wrap
}

// marchRay samples the DEM along one azimuth with the adaptive step
// Δs = max(minStep, s·Δα) and extracts silhouette crests: the running
// maximum m of the elevation angle marks visibility (el > m); each
// visibility run ends in a crest. Successive crests along a ray have
// strictly increasing elevation.
func marchRay(dem heightSampler, p *horizonParams, azDeg float64) []crest {
	R := gaussianRadius(p.lat)
	Reff := R / (1 - p.k)
	sinP0, cosP0 := math.Sincos(p.lat * dtr)
	sinA, cosA := math.Sincos(azDeg * dtr)
	dAz := p.azstep * dtr
	lon0 := p.lon * dtr

	az := math.Mod(azDeg+360, 360)
	m := math.Inf(-1)
	var crests []crest
	var last crest
	open := false // a visibility run is in progress, `last` is its top
	sMin := math.Max(2*p.minStep, 1)
	for s := sMin; s <= p.rangeM; s += math.Max(p.minStep, s*dAz) {
		psi := s / R
		sinPsi, cosPsi := math.Sincos(psi)
		sinP := sinP0*cosPsi + cosP0*sinPsi*cosA
		lat := math.Asin(sinP)
		lon := lon0 + math.Atan2(sinA*sinPsi*cosP0, cosPsi-sinP0*sinP)
		h := dem.Sample(lat/dtr, lon/dtr)
		if math.IsNaN(h) {
			continue
		}
		psiE := s / Reff
		sinE, cosE := math.Sincos(psiE)
		el := math.Atan2((Reff+h)*cosE-(Reff+p.h0), (Reff+h)*sinE)
		if el > m {
			m = el
			last = crest{az: az, el: el / dtr, s: s, h: h}
			open = true
		} else if open {
			crests = append(crests, last)
			open = false
		}
	}
	if open { // ray ended while visible: the skyline crest
		crests = append(crests, last)
	}
	return crests
}

// segmentRidges links crests of adjacent columns into ridge polylines
// (README §2.3) and returns them sorted by mean distance, descending.
func segmentRidges(cols [][]crest, wrap bool) []ridge {
	n := len(cols)
	if n == 0 {
		return nil
	}
	// next[i][j]: index in the following column linked to crest j of
	// column i, or -1. incoming marks link targets.
	next := make([][]int, n)
	incoming := make([][]bool, n)
	for i := range cols {
		next[i] = make([]int, len(cols[i]))
		incoming[i] = make([]bool, len(cols[i]))
		for j := range next[i] {
			next[i][j] = -1
		}
	}
	links := n - 1
	if wrap {
		links = n
	}
	for i := 0; i < links; i++ {
		i1 := (i + 1) % n
		claimed := make([]bool, len(cols[i1]))
		for j, a := range cols[i] {
			best, bestRel := -1, maxRelDs
			for j1, b := range cols[i1] {
				if claimed[j1] {
					continue
				}
				rel := math.Abs(a.s-b.s) / ((a.s + b.s) / 2)
				if rel < bestRel && math.Abs(a.el-b.el) < maxDEl {
					best, bestRel = j1, rel
				}
			}
			if best >= 0 {
				claimed[best] = true
				next[i][j] = best
				incoming[i1][best] = true
			}
		}
	}

	visited := make([][]bool, n)
	for i := range visited {
		visited[i] = make([]bool, len(cols[i]))
	}
	var ridges []ridge
	walk := func(i, j int) {
		var r ridge
		for steps := 0; j >= 0 && !visited[i][j] && steps < n; steps++ {
			visited[i][j] = true
			r.crests = append(r.crests, cols[i][j])
			j = next[i][j]
			i = (i + 1) % n
		}
		if len(r.crests) == 0 {
			return
		}
		var sum float64
		for _, c := range r.crests {
			sum += c.s
		}
		r.meanS = sum / float64(len(r.crests))
		ridges = append(ridges, r)
	}
	// chains starting at crests without an incoming link first, then any
	// remaining unvisited (full-circle ridges)
	for i := range cols {
		for j := range cols[i] {
			if !incoming[i][j] {
				walk(i, j)
			}
		}
	}
	for i := range cols {
		for j := range cols[i] {
			if !visited[i][j] {
				walk(i, j)
			}
		}
	}
	sort.SliceStable(ridges, func(a, b int) bool { return ridges[a].meanS > ridges[b].meanS })
	return ridges
}
