# skyliner — implementation plan (handoff)

Companion to `README.md`, which is the authoritative functional spec
and algorithm description; read it first. This file is the build
order for the coding session. Each stage ends green: `go vet`,
`go test ./...`, and the stage's acceptance check pass before moving
on. House style throughout: single `package main`, stdlib only, no
code moved into functions/files/packages before it is reused, small
in-place implementations preferred over libraries.

## Stage 0 — skeleton

`go.mod` (module name per README, go ≥1.22), empty `main.go` with the
full flag set declared and parsed into a single `config` struct, but
only `-at` echo wired up. No logic yet.

## Stage 1 — coordinate, altitude, duration parsing (`main.go`)

Parse `-at` in DD / DDM / DMS with `°'"` or ASCII substitutes,
hemisphere letters or signs, comma or whitespace separator. Parse
`-alt` as `<number><unit> <ref>` (`m`/`ft`, `agl`/`amsl`; default
`0m agl`). Parse `-range`/`-haze` with `m`/`km` suffix. `-time` is
`time.Parse(time.RFC3339, …)`.

Tests: table-driven. The three spellings of the acceptance point
(`46°06'43.6"N 8°49'49.9"E` ≡ `46°06.7267'N 8°49.8317'E` ≡
`46.112111 8.830528`) must agree to 1e-6°. Reject: mixed hemisphere
+ sign, minutes ≥ 60, seconds on a DDM string, garbage units.

## Stage 2 — LV95 ↔ WGS-84 (`dem.go`)

Implement swisstopo's published approximation formulas both ways
(~40 lines total).

Tests: swisstopo reference points (Zimmerwald, Chrischona, Pfänder,
La Givrine, Monte Generoso — official E/N/φ/λ values are in the
swisstopo "Approximate formulas" document); round-trip and absolute
agreement within 1.5 m / 0.1″. Also round-trip the acceptance point.

## Stage 3 — GeoTIFF reader (`geotiff.go`)

Imported from the vnavigator project — the file is provided in the
uploads; take it verbatim, keep or port its tests. Only requirement
on its API: open a file, expose raster size, pixel-to-model transform
(tie point + scale), and typed sample access for the pixel formats
actually present in swissALTI3D (float32) and AW3D30 (int16), plus
nodata. If the vnavigator reader lacks one of these, extend it
minimally in place; do not swap in a library.

Tests: whatever came with it, plus a fixture check on one real tile
of each dialect if small ones are available; otherwise synthesize
tiny GeoTIFFs in the test (the reader's writer counterpart, if any,
or hand-built headers) with known ramps.

## Stage 4 — DEM mosaic and sampling (`dem.go`)

Per-file dialect detection: projected CRS / coordinate magnitudes ⇒
swissALTI3D (LV95); geographic grid ⇒ AW3D30. Build an index of tile
bounding boxes at startup (header reads only); decode tiles lazily
into a small LRU (a handful of AW3D30 tiles or a few dozen ALTI3D
tiles; measure, don't guess). `Sample(lat, lon) float64` does datum
routing (WGS-84 → LV95 for Swiss tiles), bilinear interpolation,
NaN outside coverage / on nodata. Dataset priority = command-line
order.

Tests: synthetic two-tile mosaics with a linear ramp — bilinear
sampling across a tile seam must be exact; priority order verified
with overlapping synthetic datasets; NaN outside. One integration
test against a real tile pair if fixtures permit.

## Stage 5 — ray geometry and crest extraction (`horizon.go`)

Direct spherical geodesic (Gaussian radius at the vantage latitude),
exact spherical elevation-angle formula, refraction via effective
radius R/(1−k) (README §2.1). March per §2.2 with the adaptive step;
emit per-ray crest lists (α, el, s, h). Then ridge segmentation per
§2.3 and far→near ordering.

Tests are the heart of this stage; all on synthetic in-memory DEMs
implementing the same sampling interface:

- Flat plane at observer height, k = 0: the skyline elevation must
  match the horizon-dip formula −acos(R/(R+h₀)) (equivalently
  ≈ −√(2h₀/R)) to the sampling tolerance; with k = 0.13 the dip
  shrinks by the expected factor √(1−k).
- Single ideal cone of known height/distance on a flat plane:
  crest elevation and distance analytic; also verify exactly two
  layers (cone, then background skyline) and the increasing-el
  invariant along the ray.
- Two ridges, near-high and far-low: the far ridge must be fully
  occluded; raise the far ridge until it peeks out and verify the
  crossover height analytically.
- A ridge below the observer (observer on a synthetic tower):
  negative-elevation crest reported.
- Segmentation: a synthetic ridge with a gap in azimuth must yield
  two tables; a distance jump > threshold splits.

Acceptance: full 360° run at the acceptance point over real data
completes in seconds and the stdout tables look sane (skyline el
range roughly −1°…+15° for a Ticino summit vantage).

## Stage 6 — table output (`main.go`)

Format per README Outputs: per-segment header
(`# ridge N  meandist  azspan`), rows `az el dist` fixed-width,
degrees to 2 decimals, km to 1. Golden-file test on a synthetic
scene.

## Stage 7 — ephemeris (`ephem.go`)

Low-precision Meeus sun; truncated ELP-2000/82 moon (the main
periodic-term tables from Meeus ch. 47 — keep enough terms for a few
arc-minutes); obliquity, apparent sidereal time, equatorial →
topocentric az/el with **lunar horizontal parallax applied**
(non-negotiable, README §2.4); Bennett refraction on apparent
elevation; ΔT polynomial.

Tests: Meeus worked examples (25.a sun, 47.a moon) reproduced to the
stated precision of the truncation; a spot check of sun az/el against
JPL Horizons output for the acceptance point and time (agreement
≤0.05°); sanity: at 2026-08-12 19:25 CEST at the acceptance point,
sun az 279.56°, geometric el +11.41°, and moon within ~0.6° of the
sun (first contact); at 20:40 the geometric sun elevation is −1.06°
at az 292.8°. (The numbers that stood here before — az 295/el 6 and
sunset near az 305 — were bad estimates, corrected 2026-08-09 against
Horizons.)

## Stage 8 — PNG rendering (`render.go`)

Per-column painter's fill exploiting the increasing-el invariant
(README §2.5); black crest polylines; el = 0 dashed line; distance →
lightness ramp; sun/moon disks at true angular diameter with
distinct outlines; `-pxperdeg` scaling, y auto-range with padding.

Tests: golden PNG (or per-pixel assertions on a small image) for a
synthetic three-layer scene: assert layer ordering at chosen probe
pixels (near layer overpaints far), edge pixels black, a disk drawn
at a computed center. Keep goldens tiny (e.g. 360×120).

## Stage 9 — haze (`render.go`)

Blend + desaturate toward sky with weight 1 − exp(−s/L). Test: probe
pixels of the same synthetic scene at two distances; verify the
blend weights numerically; `-haze 0` bit-identical to Stage 8 golden.

## Stage 10 — peak labels (`render.go` + tiny loader in `main.go`)

TSV loader (`name lat lon elev`); projection through Stage-5
geometry; crest matching, prominence ranking, greedy collision-free
placement, leader lines, `-maxlabels` (README §2.6). Document (in
README, done) the swissNAMES3D / GeoNames one-liners that produce
the TSV; the tool never talks to the network.

Tests: synthetic scene with three cones and a TSV naming them plus a
fourth peak that is occluded: the three visible ones match and rank
by prominence, the occluded one is dropped; two peaks forced into
overlapping label rectangles: only the higher-ranked label placed.

## Stage 11 — acceptance run

The README §5 command, plus a sweep `-time` 19:25 → 20:45 in 10-min
steps writing `eclipse_HHMM.png`. Eyeball: sun/moon disks track down
and right along ~280°→~293°, terrain layering plausible against a
map, no rendering artifacts at the window edges or at azimuth 0/360
wrap (test the wrap explicitly with `-dir 350 -fov 40`).

## Deferred / consciously out of scope

Vegetation offsets; ellipsoidal geodesics; variable refraction with
temperature profile; eclipse contact-time computation; any network
data fetching. Revisit only on demonstrated need.

## Open points for the coding session

1. The vnavigator `geotiff.go` API may differ from the Stage-3
   assumption — adapt the stage, not the architecture.
2. swissALTI3D at 0.5 m resolution is enormous for 300 km panoramas.
   If tile I/O dominates, prefer the 2 m product or a pre-decimated
   copy of the tiles as input data; do not build a pyramid engine
   into the tool.
3. Moon-series truncation level: start with the largest ~20 terms in
   longitude/latitude/distance; only extend if the Stage-7 Meeus
   check misses tolerance.
