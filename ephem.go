package main

// Compact Meeus-style ephemerides (Astronomical Algorithms, 2nd ed.):
// low-precision sun (ch. 25), truncated ELP-2000/82 moon (ch. 47 main
// periodic terms), low-precision nutation and obliquity (ch. 22),
// apparent sidereal time (ch. 12), topocentric az/el with lunar
// horizontal parallax, Saemundsson/Bennett refraction, ΔT polynomial.
// Good to ~0.01° for the sun and a few arc-minutes for the moon — ample
// for placing disks on a panorama, useless for eclipse contact times.

import (
	"math"
	"time"
)

func sind(d float64) float64 { return math.Sin(d * dtr) }
func cosd(d float64) float64 { return math.Cos(d * dtr) }

// norm360 reduces an angle to [0,360) for any sign and magnitude.
func norm360(d float64) float64 { return math.Mod(math.Mod(d, 360)+360, 360) }

// julianDay returns the Julian Day of t (UT).
func julianDay(t time.Time) float64 {
	t = t.UTC()
	y, m := t.Year(), int(t.Month())
	d := float64(t.Day()) + (float64(t.Hour())+float64(t.Minute())/60+
		(float64(t.Second())+float64(t.Nanosecond())/1e9)/3600)/24
	if m <= 2 {
		y, m = y-1, m+12
	}
	a := y / 100
	b := 2 - a + a/4
	return math.Floor(365.25*float64(y+4716)) + math.Floor(30.6001*float64(m+1)) +
		d + float64(b) - 1524.5
}

// deltaT approximates TT−UT1 in seconds (Espenak/Meeus polynomial,
// valid 2005–2050; ~72 s in 2026).
func deltaT(year float64) float64 {
	t := year - 2000
	return 62.92 + 0.32217*t + 0.005589*t*t
}

// nutation returns Δψ, Δε in arcseconds (ch. 22, 0.5″ class).
func nutation(T float64) (dpsi, deps float64) {
	om := 125.04452 - 1934.136261*T
	ls := 280.4665 + 36000.7698*T // mean longitude sun
	lm := 218.3165 + 481267.8813*T
	dpsi = -17.20*sind(om) - 1.32*sind(2*ls) - 0.23*sind(2*lm) + 0.21*sind(2*om)
	deps = 9.20*cosd(om) + 0.57*cosd(2*ls) + 0.10*cosd(2*lm) - 0.09*cosd(2*om)
	return
}

// meanObliquity in degrees (22.2).
func meanObliquity(T float64) float64 {
	return 23 + 26/60.0 + (21.448-46.8150*T-0.00059*T*T+0.001813*T*T*T)/3600
}

// sunGeo returns the sun's apparent geocentric longitude (degrees) and
// distance (AU) at T Julian centuries TD from J2000 (ch. 25).
func sunGeo(T float64) (lamApp, rAU float64) {
	L0 := 280.46646 + 36000.76983*T + 0.0003032*T*T
	M := 357.52911 + 35999.05029*T - 0.0001537*T*T
	e := 0.016708634 - 0.000042037*T - 0.0000001267*T*T
	C := (1.914602-0.004817*T-0.000014*T*T)*sind(M) +
		(0.019993-0.000101*T)*sind(2*M) + 0.000289*sind(3*M)
	theta := L0 + C
	nu := M + C
	rAU = 1.000001018 * (1 - e*e) / (1 + e*cosd(nu))
	om := 125.04 - 1934.136*T
	lamApp = theta - 0.00569 - 0.00478*sind(om)
	return norm360(lamApp), rAU
}

// moonTermLR is one row of Meeus table 47.A: arguments D,M,M',F and the
// Σl (1e-6 degree) and Σr (1e-3 km) coefficients.
var moonTermLR = [][6]float64{
	{0, 0, 1, 0, 6288774, -20905355},
	{2, 0, -1, 0, 1274027, -3699111},
	{2, 0, 0, 0, 658314, -2955968},
	{0, 0, 2, 0, 213618, -569925},
	{0, 1, 0, 0, -185116, 48888},
	{0, 0, 0, 2, -114332, -3149},
	{2, 0, -2, 0, 58793, 246158},
	{2, -1, -1, 0, 57066, -152138},
	{2, 0, 1, 0, 53322, -170733},
	{2, -1, 0, 0, 45758, -204586},
	{0, 1, -1, 0, -40923, -129620},
	{1, 0, 0, 0, -34720, 108743},
	{0, 1, 1, 0, -30383, 104755},
	{2, 0, 0, -2, 15327, 10321},
	{0, 0, 1, 2, -12528, 0},
	{0, 0, 1, -2, 10980, 79661},
	{4, 0, -1, 0, 10675, -34782},
	{0, 0, 3, 0, 10034, -23210},
	{4, 0, -2, 0, 8548, -21636},
	{2, 1, -1, 0, -7888, 24208},
	{2, 1, 0, 0, -6766, 30824},
	{1, 0, -1, 0, -5163, -8379},
	{1, 1, 0, 0, 4987, -16675},
	{2, -1, 1, 0, 4036, -12831},
	{2, 0, 2, 0, 3994, -10445},
	{4, 0, 0, 0, 3861, -11650},
	{2, 0, -3, 0, 3665, 14403},
	{0, 1, -2, 0, -2689, -7003},
	{2, 0, -1, 2, -2602, 0},
	{2, -1, -2, 0, 2390, 10056},
	{1, 0, 1, 0, -2348, 6322},
	{2, -2, 0, 0, 2236, -9884},
}

// moonTermB is one row of Meeus table 47.B: arguments D,M,M',F and the
// Σb (1e-6 degree) coefficient.
var moonTermB = [][5]float64{
	{0, 0, 0, 1, 5128122},
	{0, 0, 1, 1, 280602},
	{0, 0, 1, -1, 277693},
	{2, 0, 0, -1, 173237},
	{2, 0, -1, 1, 55413},
	{2, 0, -1, -1, 46271},
	{2, 0, 0, 1, 32573},
	{0, 0, 2, 1, 17198},
	{2, 0, 1, -1, 9266},
	{0, 0, 2, -1, 8822},
	{2, -1, 0, -1, 8216},
	{2, 0, -2, -1, 4324},
	{2, 0, 1, 1, 4200},
	{2, 1, 0, -1, -3359},
	{2, -1, -1, 1, 2463},
	{2, -1, 0, 1, 2211},
	{2, -1, -1, -1, 2065},
	{0, 1, -1, -1, -1870},
	{4, 0, -1, -1, 1828},
	{0, 1, 0, 1, -1794},
}

// moonGeo returns the moon's geocentric longitude and latitude (degrees,
// mean equinox of date, nutation not applied) and distance (km) at T
// Julian centuries TD from J2000 (ch. 47, truncated series).
func moonGeo(T float64) (lam, bet, distKm float64) {
	T2, T3, T4 := T*T, T*T*T, T*T*T*T
	Lp := 218.3164477 + 481267.88123421*T - 0.0015786*T2 + T3/538841 - T4/65194000
	D := 297.8501921 + 445267.1114034*T - 0.0018819*T2 + T3/545868 - T4/113065000
	M := 357.5291092 + 35999.0502909*T - 0.0001536*T2 + T3/24490000
	Mp := 134.9633964 + 477198.8675055*T + 0.0087414*T2 + T3/69699 - T4/14712000
	F := 93.2720950 + 483202.0175233*T - 0.0036539*T2 - T3/3526000 + T4/863310000
	A1 := 119.75 + 131.849*T
	A2 := 53.09 + 479264.290*T
	A3 := 313.45 + 481266.484*T
	E := 1 - 0.002516*T - 0.0000074*T*T

	var sl, sr, sb float64
	for _, t := range moonTermLR {
		arg := t[0]*D + t[1]*M + t[2]*Mp + t[3]*F
		f := 1.0
		if m := math.Abs(t[1]); m == 1 {
			f = E
		} else if m == 2 {
			f = E * E
		}
		sl += t[4] * f * sind(arg)
		sr += t[5] * f * cosd(arg)
	}
	sl += 3958*sind(A1) + 1962*sind(Lp-F) + 318*sind(A2)
	for _, t := range moonTermB {
		arg := t[0]*D + t[1]*M + t[2]*Mp + t[3]*F
		f := 1.0
		if m := math.Abs(t[1]); m == 1 {
			f = E
		} else if m == 2 {
			f = E * E
		}
		sb += t[4] * f * sind(arg)
	}
	sb += -2235*sind(Lp) + 382*sind(A3) + 175*sind(A1-F) + 175*sind(A1+F) +
		127*sind(Lp-Mp) - 115*sind(Lp+Mp)

	lam = norm360(Lp + sl/1e6)
	bet = sb / 1e6
	distKm = 385000.56 + sr/1000
	return
}

// toEquatorial converts ecliptical λ,β (degrees) to right ascension and
// declination (degrees) for obliquity eps.
func toEquatorial(lam, bet, eps float64) (ra, dec float64) {
	ra = math.Atan2(sind(lam)*cosd(eps)-math.Tan(bet*dtr)*sind(eps), cosd(lam)) / dtr
	dec = math.Asin(sind(bet)*cosd(eps)+cosd(bet)*sind(eps)*sind(lam)) / dtr
	return norm360(ra), dec
}

// siderealApp returns the apparent sidereal time at Greenwich in degrees
// for jd (UT); dpsi arcsec, eps degrees.
func siderealApp(jd, dpsi, eps float64) float64 {
	T := (jd - 2451545) / 36525
	th := 280.46061837 + 360.98564736629*(jd-2451545) + 0.000387933*T*T - T*T*T/38710000
	th += dpsi * cosd(eps) / 3600
	return norm360(th)
}

// refractionDeg is Saemundsson's inverse-Bennett formula: refraction in
// degrees to add to the true (geometric) elevation elDeg.
func refractionDeg(elDeg float64) float64 {
	return 1.02 / math.Tan((elDeg+10.3/(elDeg+5.11))*dtr) / 60
}

// A celestial body placed on the panorama.
type celestial struct {
	az, el    float64 // topocentric degrees; el includes refraction
	elGeo     float64 // geometric (unrefracted) elevation
	radiusDeg float64 // apparent angular radius
}

// place converts geocentric ecliptical coordinates to topocentric az/el
// for the observer, applying horizontal parallax in elevation and
// refraction.
func place(lam, bet, distKm, eps, theta0, lat, lon float64) celestial {
	ra, dec := toEquatorial(lam, bet, eps)
	H := theta0 + lon - ra // hour angle, degrees, west positive
	sinEl := sind(lat)*sind(dec) + cosd(lat)*cosd(dec)*cosd(H)
	el := math.Asin(sinEl) / dtr
	az := math.Mod(math.Atan2(sind(H), cosd(H)*sind(lat)-math.Tan(dec*dtr)*cosd(lat))/dtr+180+360, 360)
	par := math.Asin(6378.14/distKm) / dtr // horizontal parallax
	el -= par * cosd(el)
	return celestial{az: az, el: el + refractionDeg(el), elGeo: el}
}

// sunMoon returns both disks for the given instant and observer.
func sunMoon(when time.Time, lat, lon float64) (sun, moon celestial) {
	jd := julianDay(when)
	y := float64(when.UTC().Year()) + float64(when.UTC().YearDay())/365.25
	T := (jd + deltaT(y)/86400 - 2451545) / 36525
	dpsi, deps := nutation(T)
	eps := meanObliquity(T) + deps/3600
	theta0 := siderealApp(jd, dpsi, eps)

	lamS, rAU := sunGeo(T)
	sun = place(lamS, 0, rAU*1.495978707e8, eps, theta0, lat, lon)
	sun.radiusDeg = 0.266563 / rAU // 959.63″ at 1 AU

	lamM, betM, distM := moonGeo(T)
	moon = place(lamM+dpsi/3600, betM, distM, eps, theta0, lat, lon)
	moon.radiusDeg = math.Asin(1737.4/distM) / dtr
	return
}
