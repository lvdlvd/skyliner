package main

import (
	"image"
	"image/color"
	"math"
	"sort"
	"strconv"
	"strings"
)

// Panorama rendering (README §2.5): equirectangular panel, x = azimuth
// across the window, y = elevation, same linear scale both axes. Per
// image column the crest list is painted farthest first, each layer
// filled from its crest down to the bottom edge; the §2.2 invariant
// (nearer crests are lower) makes this per-column painter's fill exact.

type renderParams struct {
	az0, fov, azstep float64 // window: first column azimuth, width, sampling
	pxperdeg         float64
	rangeM, hazeM    float64
	refracted        bool    // draw disks at refracted elevation
	elMin, elMax     float64 // vertical auto-range; filled in by render
}

var (
	skyColor    = color.RGBA{250, 251, 253, 255}
	nearColor   = color.RGBA{25, 45, 85, 255}
	farColor    = color.RGBA{200, 215, 235, 255}
	edgeColor   = color.RGBA{0, 0, 0, 255}
	dashColor   = color.RGBA{120, 120, 120, 255}
	sunFill     = color.RGBA{255, 231, 120, 255}
	sunOutline  = color.RGBA{232, 122, 0, 255}
	moonFill    = color.RGBA{226, 226, 232, 255}
	moonOutline = color.RGBA{70, 70, 100, 255}
)

func lerp8(a, b uint8, t float64) uint8 { return uint8(float64(a) + (float64(b)-float64(a))*t + 0.5) }

func mix(a, b color.RGBA, t float64) color.RGBA {
	return color.RGBA{lerp8(a.R, b.R, t), lerp8(a.G, b.G, t), lerp8(a.B, b.B, t), 255}
}

// layerColor maps a crest distance to its fill color: lightness ramp
// with distance, then the single-scattering haze blend + desaturation
// with weight 1−exp(−s/L) (README §2.5, hazeM = 0 disables).
func layerColor(s, rangeM, hazeM float64) color.RGBA {
	t := math.Min(1, math.Max(0, s/rangeM))
	c := mix(nearColor, farColor, t)
	if hazeM > 0 {
		w := 1 - math.Exp(-s/hazeM)
		luma := uint8(0.299*float64(c.R) + 0.587*float64(c.G) + 0.114*float64(c.B) + 0.5)
		c = mix(mix(c, color.RGBA{luma, luma, luma, 255}, w), skyColor, w)
	}
	return c
}

// render paints the panorama. cols are the per-azimuth crest lists from
// marchAll (window order), ridges the segmented polylines; sun and moon
// may be nil.
func render(cols [][]crest, ridges []ridge, rp *renderParams, sun, moon *celestial,
	labels []peakLabel, maxlabels int) *image.RGBA {
	// vertical auto-range over all crests and disks, with padding
	elMin, elMax := math.Inf(1), math.Inf(-1)
	for _, col := range cols {
		for _, c := range col {
			elMin, elMax = math.Min(elMin, c.el), math.Max(elMax, c.el)
		}
	}
	for _, b := range []*celestial{sun, moon} {
		if b != nil {
			el := b.elGeo
			if rp.refracted {
				el = b.el
			}
			elMin = math.Min(elMin, el-b.radiusDeg)
			elMax = math.Max(elMax, el+b.radiusDeg)
		}
	}
	if math.IsInf(elMin, 1) {
		elMin, elMax = -1, 1
	}
	const pad = 0.5 // degrees
	elMin, elMax = elMin-pad, elMax+pad
	rp.elMin, rp.elMax = elMin, elMax

	W := int(math.Round(rp.fov * rp.pxperdeg))
	H := int(math.Round((elMax - elMin) * rp.pxperdeg))
	img := image.NewRGBA(image.Rect(0, 0, W, H))

	xOf := func(az float64) float64 {
		return math.Mod(az-rp.az0+720, 360) * rp.pxperdeg
	}
	yOf := func(el float64) float64 {
		return (elMax - el) * rp.pxperdeg
	}
	set := func(x, y int, c color.RGBA) {
		if x >= 0 && x < W && y >= 0 && y < H {
			img.SetRGBA(x, y, c)
		}
	}

	// sky
	for y := 0; y < H; y++ {
		for x := 0; x < W; x++ {
			img.SetRGBA(x, y, skyColor)
		}
	}

	// per-column painter's fill, farthest crest first
	n := len(cols)
	for x := 0; x < W; x++ {
		azOff := (float64(x) + 0.5) / rp.pxperdeg
		j := int(math.Round(azOff / rp.azstep))
		if j < 0 {
			j = 0
		}
		if j >= n {
			j = n - 1
		}
		col := cols[j]
		for i := len(col) - 1; i >= 0; i-- {
			c := layerColor(col[i].s, rp.rangeM, rp.hazeM)
			for y := int(yOf(col[i].el)); y < H; y++ {
				set(x, y, c)
			}
		}
	}

	// astronomical horizon: thin dashed line at el = 0
	if elMin < 0 && elMax > 0 {
		y := int(yOf(0))
		for x := 0; x < W; x++ {
			if x%10 < 6 {
				set(x, y, dashColor)
			}
		}
	}

	// crest polylines in black
	for _, r := range ridges {
		pv := r.crests[0]
		drawLine(set, xOf(pv.az), yOf(pv.el), xOf(pv.az), yOf(pv.el), edgeColor)
		for _, c := range r.crests[1:] {
			x0, x1 := xOf(pv.az), xOf(c.az)
			// a polyline never jumps more than one azimuth column; a
			// larger gap is the window seam of a wrapped panorama
			if math.Abs(x1-x0) <= 2*rp.azstep*rp.pxperdeg+1 {
				drawLine(set, x0, yOf(pv.el), x1, yOf(c.el), edgeColor)
			}
			pv = c
		}
	}

	// celestial disks at true angular size, sun behind moon
	for _, b := range []struct {
		c       *celestial
		fill, o color.RGBA
	}{{sun, sunFill, sunOutline}, {moon, moonFill, moonOutline}} {
		if b.c == nil {
			continue
		}
		el := b.c.elGeo
		if rp.refracted {
			el = b.c.el
		}
		drawDisk(set, xOf(b.c.az), yOf(el), b.c.radiusDeg*rp.pxperdeg, b.fill, b.o)
	}

	drawLabels(set, placeLabels(labels, rp, elMax, maxlabels))
	return img
}

// Frame ticks: azimuth along the bottom (stubs along the top), elevation
// along the left (stubs along the right), with numeric labels. Drawn
// white below the astronomical horizon (over dark terrain fill) and
// black above it (over light sky). Suppressed by -noticks.

var tickWhite = color.RGBA{255, 255, 255, 255}

// niceTickStep picks the smallest of the usual round degree steps that
// keeps ticks at least minPx apart.
func niceTickStep(pxperdeg, minPx float64) float64 {
	for _, s := range []float64{0.1, 0.2, 0.5, 1, 2, 5, 10, 15, 30, 45} {
		if s*pxperdeg >= minPx {
			return s
		}
	}
	return 90
}

func fmtDeg(v float64) string {
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func drawTicks(img *image.RGBA, rp *renderParams) {
	W, H := img.Bounds().Dx(), img.Bounds().Dy()
	set := func(x, y int, c color.RGBA) {
		if x >= 0 && x < W && y >= 0 && y < H {
			img.SetRGBA(x, y, c)
		}
	}
	colorAt := func(el float64) color.RGBA {
		if el < 0 {
			return tickWhite
		}
		return edgeColor
	}

	// elevation ticks, left edge with labels, right edge stubs
	elStep := niceTickStep(rp.pxperdeg, 30)
	for k := int(math.Ceil(rp.elMin / elStep)); float64(k)*elStep <= rp.elMax; k++ {
		if k == 0 {
			continue // the dashed line already marks the horizon
		}
		el := float64(k) * elStep
		y := int((rp.elMax - el) * rp.pxperdeg)
		c := colorAt(el)
		for x := 0; x < 5; x++ {
			set(x, y, c)
		}
		for x := W - 5; x < W; x++ {
			set(x, y, c)
		}
		drawText(set, 7, y-3, fmtDeg(el), c)
	}

	// azimuth ticks, bottom edge with labels, top edge stubs
	azStep := niceTickStep(rp.pxperdeg, 50)
	elBot := rp.elMin + 14/rp.pxperdeg // elevation at label height
	for k := int(math.Ceil(rp.az0 / azStep)); float64(k)*azStep <= rp.az0+rp.fov; k++ {
		a := float64(k) * azStep
		x := int((a - rp.az0) * rp.pxperdeg)
		c := colorAt(elBot)
		for y := H - 5; y < H; y++ {
			set(x, y, c)
		}
		ct := colorAt(rp.elMax)
		for y := 0; y < 4; y++ {
			set(x, y, ct)
		}
		label := fmtDeg(norm360(a))
		lx := x - 3*len(label)
		if lx < 1 {
			lx = 1
		}
		if lx > W-1-6*len(label) {
			lx = W - 1 - 6*len(label)
		}
		drawText(set, lx, H-14, label, c)
	}
}

// Peak labels (README §2.6).

// A peakLabel is a named summit matched to a silhouette crest.
type peakLabel struct {
	name       string
	az, el, s  float64 // matched crest position
	prominence float64 // elevation above the local median skyline
}

// matchPeaks projects each peak through the ray geometry and matches it
// against the crest columns: the crest at the peak's azimuth must agree
// in distance (±2 DEM cells, but never tighter than 0.5% of the
// distance — named summits sit a few cells off the DEM-visible crest)
// and elevation (±0.2°). Matched peaks are ranked by prominence above
// the ±2° median skyline. Result is sorted by rank.
func matchPeaks(peaks []peak, cols [][]crest, p *horizonParams) []peakLabel {
	R := gaussianRadius(p.lat)
	Reff := R / (1 - p.k)
	n := len(cols)
	az0 := p.dir - p.fov/2

	skylineEl := func(j int) (float64, bool) {
		if j < 0 || j >= n || len(cols[j]) == 0 {
			return 0, false
		}
		return cols[j][len(cols[j])-1].el, true
	}

	var labels []peakLabel
	for _, pk := range peaks {
		s := sphereDist(p.lat, p.lon, pk.lat, pk.lon, R)
		if s < 1 || s > p.rangeM {
			continue
		}
		az := obsAz(p.lat, p.lon, pk.lat, pk.lon)
		off := math.Mod(az-az0+720, 360)
		if off > p.fov {
			continue
		}
		psiE := s / Reff
		sinE, cosE := math.Sincos(psiE)
		el := math.Atan2((Reff+pk.elev)*cosE-(Reff+p.h0), (Reff+pk.elev)*sinE) / dtr

		j := int(math.Round(off / p.azstep))
		if j < 0 || j >= n {
			continue
		}
		cell := p.matchRes
		if cell == 0 {
			cell = p.minStep
		}
		dTol := math.Max(2*cell, 0.005*s)
		var m *crest
		for i := range cols[j] {
			c := &cols[j][i]
			if math.Abs(c.s-s) <= dTol && math.Abs(c.el-el) <= 0.2 {
				m = c
				break
			}
		}
		if m == nil {
			continue
		}
		// prominence proxy: matched elevation above the median skyline
		// in a ±2° neighborhood
		var sky []float64
		w := int(2 / p.azstep)
		for dj := -w; dj <= w; dj++ {
			if e, ok := skylineEl(j + dj); ok {
				sky = append(sky, e)
			}
		}
		sort.Float64s(sky)
		med := 0.0
		if len(sky) > 0 {
			med = sky[len(sky)/2]
		}
		labels = append(labels, peakLabel{
			name: pk.name, az: m.az, el: m.el, s: m.s, prominence: m.el - med,
		})
	}
	sort.SliceStable(labels, func(a, b int) bool {
		return labels[a].prominence > labels[b].prominence
	})
	return labels
}

// A placedLabel has its final pixel rectangle and anchor.
type placedLabel struct {
	peakLabel
	x, y, w, h int // text box (top-left, size)
	ax, ay     int // leader anchor on the crest
}

// placeLabels assigns label rectangles greedily in rank order, dropping
// any that would collide with an already placed one or exceed the cap
// of maxlabels per 60° of window.
func placeLabels(labels []peakLabel, rp *renderParams, elMax float64, maxlabels int) []placedLabel {
	cap := int(math.Max(1, math.Round(float64(maxlabels)*rp.fov/60)))
	var placed []placedLabel
	for _, l := range labels {
		if len(placed) >= cap {
			break
		}
		tw := 6*len(foldName(l.name)) + 2
		ax := int(math.Mod(l.az-rp.az0+720, 360) * rp.pxperdeg)
		ay := int((elMax - l.el) * rp.pxperdeg)
		p := placedLabel{peakLabel: l,
			x: ax - tw/2, y: ay - 28, w: tw, h: 9, ax: ax, ay: ay}
		if p.y < 1 { // keep text inside the image for crests near the top
			p.y = 1
		}
		hit := false
		for _, q := range placed {
			if p.x < q.x+q.w && q.x < p.x+p.w && p.y < q.y+q.h && q.y < p.y+p.h {
				hit = true
				break
			}
		}
		if !hit {
			placed = append(placed, p)
		}
	}
	return placed
}

// drawLabels renders the placed labels: text and a vertical leader line
// down to the crest.
func drawLabels(set func(int, int, color.RGBA), placed []placedLabel) {
	for _, p := range placed {
		drawText(set, p.x+1, p.y+1, foldName(p.name), edgeColor)
		for y := p.y + p.h; y < p.ay-1; y++ {
			set(p.ax, y, edgeColor)
		}
	}
}

// foldName uppercases and strips accents so the 5x7 caps font can
// render Swiss peak names.
func foldName(s string) string {
	s = strings.ToUpper(s)
	var b strings.Builder
	for _, r := range s {
		if x, ok := accentFold[r]; ok {
			r = x
		}
		if _, ok := font5x7[r]; !ok {
			r = ' '
		}
		b.WriteRune(r)
	}
	return b.String()
}

var accentFold = map[rune]rune{
	'À': 'A', 'Á': 'A', 'Â': 'A', 'Ã': 'A', 'Ä': 'A', 'Å': 'A',
	'È': 'E', 'É': 'E', 'Ê': 'E', 'Ë': 'E',
	'Ì': 'I', 'Í': 'I', 'Î': 'I', 'Ï': 'I',
	'Ò': 'O', 'Ó': 'O', 'Ô': 'O', 'Õ': 'O', 'Ö': 'O',
	'Ù': 'U', 'Ú': 'U', 'Û': 'U', 'Ü': 'U',
	'Ç': 'C', 'Ñ': 'N', 'ß': 'S',
}

// drawText renders s at (x,y) top-left in the 5x7 font, 6 px advance.
func drawText(set func(int, int, color.RGBA), x, y int, s string, c color.RGBA) {
	for _, r := range s {
		g, ok := font5x7[r]
		if !ok {
			x += 6
			continue
		}
		for row := 0; row < 7; row++ {
			for col := 0; col < 5; col++ {
				if g[row]&(1<<(4-col)) != 0 {
					set(x+col, y+row, c)
				}
			}
		}
		x += 6
	}
}

// font5x7: capitals, digits and minimal punctuation, 5 bits per row.
var font5x7 = map[rune][7]uint8{
	' ':  {0, 0, 0, 0, 0, 0, 0},
	'-':  {0, 0, 0, 0b01110, 0, 0, 0},
	'.':  {0, 0, 0, 0, 0, 0b00100, 0b00100},
	'\'': {0b00100, 0b00100, 0, 0, 0, 0, 0},
	'(':  {0b00010, 0b00100, 0b01000, 0b01000, 0b01000, 0b00100, 0b00010},
	')':  {0b01000, 0b00100, 0b00010, 0b00010, 0b00010, 0b00100, 0b01000},
	'/':  {0b00001, 0b00001, 0b00010, 0b00100, 0b01000, 0b10000, 0b10000},
	'0':  {0b01110, 0b10001, 0b10011, 0b10101, 0b11001, 0b10001, 0b01110},
	'1':  {0b00100, 0b01100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'2':  {0b01110, 0b10001, 0b00001, 0b00010, 0b00100, 0b01000, 0b11111},
	'3':  {0b11111, 0b00010, 0b00100, 0b00010, 0b00001, 0b10001, 0b01110},
	'4':  {0b00010, 0b00110, 0b01010, 0b10010, 0b11111, 0b00010, 0b00010},
	'5':  {0b11111, 0b10000, 0b11110, 0b00001, 0b00001, 0b10001, 0b01110},
	'6':  {0b00110, 0b01000, 0b10000, 0b11110, 0b10001, 0b10001, 0b01110},
	'7':  {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b01000, 0b01000},
	'8':  {0b01110, 0b10001, 0b10001, 0b01110, 0b10001, 0b10001, 0b01110},
	'9':  {0b01110, 0b10001, 0b10001, 0b01111, 0b00001, 0b00010, 0b01100},
	'A':  {0b01110, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'B':  {0b11110, 0b10001, 0b10001, 0b11110, 0b10001, 0b10001, 0b11110},
	'C':  {0b01110, 0b10001, 0b10000, 0b10000, 0b10000, 0b10001, 0b01110},
	'D':  {0b11100, 0b10010, 0b10001, 0b10001, 0b10001, 0b10010, 0b11100},
	'E':  {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b11111},
	'F':  {0b11111, 0b10000, 0b10000, 0b11110, 0b10000, 0b10000, 0b10000},
	'G':  {0b01110, 0b10001, 0b10000, 0b10111, 0b10001, 0b10001, 0b01111},
	'H':  {0b10001, 0b10001, 0b10001, 0b11111, 0b10001, 0b10001, 0b10001},
	'I':  {0b01110, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b01110},
	'J':  {0b00111, 0b00010, 0b00010, 0b00010, 0b00010, 0b10010, 0b01100},
	'K':  {0b10001, 0b10010, 0b10100, 0b11000, 0b10100, 0b10010, 0b10001},
	'L':  {0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b10000, 0b11111},
	'M':  {0b10001, 0b11011, 0b10101, 0b10101, 0b10001, 0b10001, 0b10001},
	'N':  {0b10001, 0b11001, 0b10101, 0b10011, 0b10001, 0b10001, 0b10001},
	'O':  {0b01110, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110},
	'P':  {0b11110, 0b10001, 0b10001, 0b11110, 0b10000, 0b10000, 0b10000},
	'Q':  {0b01110, 0b10001, 0b10001, 0b10001, 0b10101, 0b10010, 0b01101},
	'R':  {0b11110, 0b10001, 0b10001, 0b11110, 0b10100, 0b10010, 0b10001},
	'S':  {0b01111, 0b10000, 0b10000, 0b01110, 0b00001, 0b00001, 0b11110},
	'T':  {0b11111, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100, 0b00100},
	'U':  {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01110},
	'V':  {0b10001, 0b10001, 0b10001, 0b10001, 0b10001, 0b01010, 0b00100},
	'W':  {0b10001, 0b10001, 0b10001, 0b10101, 0b10101, 0b10101, 0b01010},
	'X':  {0b10001, 0b10001, 0b01010, 0b00100, 0b01010, 0b10001, 0b10001},
	'Y':  {0b10001, 0b10001, 0b01010, 0b00100, 0b00100, 0b00100, 0b00100},
	'Z':  {0b11111, 0b00001, 0b00010, 0b00100, 0b01000, 0b10000, 0b11111},
}

// drawLine draws a 1-px line with a simple DDA.
func drawLine(set func(int, int, color.RGBA), x0, y0, x1, y1 float64, c color.RGBA) {
	steps := math.Max(math.Abs(x1-x0), math.Abs(y1-y0))
	nsteps := int(steps) + 1
	for i := 0; i <= nsteps; i++ {
		t := float64(i) / float64(nsteps)
		set(int(x0+(x1-x0)*t), int(y0+(y1-y0)*t), c)
	}
}

// drawDisk fills a circle and strokes a 1-px outline.
func drawDisk(set func(int, int, color.RGBA), cx, cy, r float64, fill, outline color.RGBA) {
	for dy := -int(r) - 1; dy <= int(r)+1; dy++ {
		y := int(cy) + dy
		half := r*r - float64(dy)*float64(dy)
		if half < 0 {
			continue
		}
		half = math.Sqrt(half)
		for x := int(cx - half); x <= int(cx+half); x++ {
			set(x, y, fill)
		}
	}
	for a := 0.0; a < 2*math.Pi; a += 1 / (2 * math.Max(r, 1)) {
		set(int(cx+r*math.Cos(a)), int(cy+r*math.Sin(a)), outline)
	}
}
