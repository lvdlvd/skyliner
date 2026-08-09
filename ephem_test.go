package main

import (
	"math"
	"testing"
	"time"
)

// sep returns the angular separation in degrees between two az/el
// directions.
func sep(az1, el1, az2, el2 float64) float64 {
	s := sind(el1)*sind(el2) + cosd(el1)*cosd(el2)*cosd(az1-az2)
	return math.Acos(math.Min(1, math.Max(-1, s))) / dtr
}

func TestJulianDay(t *testing.T) {
	// Meeus example 7.a: 1957 Oct 4.81 UT = JD 2436116.31
	tt := time.Date(1957, 10, 4, 19, 26, 24, 0, time.UTC)
	if jd := julianDay(tt); math.Abs(jd-2436116.31) > 1e-4 {
		t.Errorf("JD = %.5f, want 2436116.31", jd)
	}
	// J2000.0
	tt = time.Date(2000, 1, 1, 12, 0, 0, 0, time.UTC)
	if jd := julianDay(tt); jd != 2451545.0 {
		t.Errorf("JD = %.5f, want 2451545", jd)
	}
}

// Meeus example 25.a: 1992 October 13.0 TD.
func TestSunMeeus25a(t *testing.T) {
	T := (2448908.5 - 2451545) / 36525
	lam, r := sunGeo(T)
	if math.Abs(lam-199.90895) > 0.001 {
		t.Errorf("apparent λ = %.5f, want 199.90895", lam)
	}
	if math.Abs(r-0.99766) > 0.0001 {
		t.Errorf("R = %.5f AU, want 0.99766", r)
	}
	// apparent α, δ (book: 198.38083°, −7.78507°); the low-precision
	// method is stated good to 0.01°
	_, deps := nutation(T)
	om := 125.04 - 1934.136*T
	eps := meanObliquity(T) + deps/3600 + 0.00256*cosd(om)
	ra, dec := toEquatorial(lam, 0, eps)
	if math.Abs(ra-198.38083) > 0.01 || math.Abs(dec-(-7.78507)) > 0.01 {
		t.Errorf("α,δ = %.5f, %.5f, want 198.38083, -7.78507", ra, dec)
	}
}

// Meeus example 47.a: 1992 April 12.0 TD. Full-series values:
// λ = 133.162655°, β = −3.229126°, Δ = 368409.7 km. The truncated
// series must land within a few arc-minutes.
func TestMoonMeeus47a(t *testing.T) {
	T := (2448724.5 - 2451545) / 36525
	lam, bet, d := moonGeo(T)
	if math.Abs(lam-133.162655) > 0.05 {
		t.Errorf("λ = %.6f, want 133.162655 ± 0.05", lam)
	}
	if math.Abs(bet-(-3.229126)) > 0.02 {
		t.Errorf("β = %.6f, want -3.229126 ± 0.02", bet)
	}
	if math.Abs(d-368409.7) > 200 {
		t.Errorf("Δ = %.1f km, want 368409.7 ± 200", d)
	}
	// horizontal parallax π = 0.991990°
	if par := math.Asin(6378.14/d) / dtr; math.Abs(par-0.991990) > 0.001 {
		t.Errorf("π = %.6f, want 0.991990", par)
	}
}

// The acceptance scenario: partial eclipse of 2026-08-12 seen from
// 46.112111N 8.830528E. Reference values fetched 2026-08-09 from JPL
// Horizons (airless, geometric, this site): sun 17:25 UTC az 279.5645
// el 11.4122, 18:40 UTC az 292.7975 el −1.0595; moon 17:25 UTC az
// 280.0841 el 11.2000. (The original README guesses of az 295/el 6
// at first contact were wrong; README corrected to these.)
func TestEclipseEvening(t *testing.T) {
	loc := time.FixedZone("CEST", 2*3600)
	const lat, lon = 46.112111, 8.830528

	sun, moon := sunMoon(time.Date(2026, 8, 12, 19, 25, 0, 0, loc), lat, lon)
	if math.Abs(sun.az-279.5645) > 0.05 || math.Abs(sun.elGeo-11.4122) > 0.05 {
		t.Errorf("sun az/elGeo = %.4f %.4f, want 279.5645 11.4122", sun.az, sun.elGeo)
	}
	if math.Abs(moon.az-280.0841) > 0.05 || math.Abs(moon.elGeo-11.2000) > 0.05 {
		t.Errorf("moon az/elGeo = %.4f %.4f, want 280.0841 11.2000", moon.az, moon.elGeo)
	}
	// first contact: limb separation ~(r_sun + r_moon)
	if d := sep(sun.az, sun.elGeo, moon.az, moon.elGeo); d < 0.4 || d > 0.65 {
		t.Errorf("sun-moon separation at first contact = %.3f°, want ~0.52", d)
	}
	if sun.radiusDeg < 0.25 || sun.radiusDeg > 0.28 ||
		moon.radiusDeg < 0.24 || moon.radiusDeg > 0.29 {
		t.Errorf("disk radii: sun %.4f moon %.4f", sun.radiusDeg, moon.radiusDeg)
	}

	sun2, _ := sunMoon(time.Date(2026, 8, 12, 20, 40, 0, 0, loc), lat, lon)
	if math.Abs(sun2.az-292.7975) > 0.05 || math.Abs(sun2.elGeo-(-1.0595)) > 0.05 {
		t.Errorf("sun az/elGeo at 20:40 = %.4f %.4f, want 292.7975 -1.0595", sun2.az, sun2.elGeo)
	}
}
