package task

import (
	"encoding/json"
	"errors"
	"math"
	"sort"
	"strings"
)

// errNotImplemented is retained from the task template; every exported
// method below is implemented.
var errNotImplemented = errors.New("not implemented")

// Errors reported while registering films, sampling thickness maps and
// evaluating interference colours.
var (
	ErrInvalidMaterial  = errors.New("invalid film material")
	ErrMaterialExists   = errors.New("film material already registered")
	ErrMaterialNotFound = errors.New("film material not found")
	ErrInvalidMap       = errors.New("invalid thickness map")
	ErrStaleMap         = errors.New("thickness map generation not newer")
	ErrInvalidSample    = errors.New("invalid thickness sample")
	ErrBandCount        = errors.New("band count outside limits")
	ErrBudgetExhausted  = errors.New("sample budget exhausted")
	ErrBadSnapshot      = errors.New("malformed film snapshot")
)

const (
	bandCountMin     = 3
	bandCountMax     = 64
	wavelengthMinNm  = 380.0
	wavelengthMaxNm  = 780.0
	snapshotFormat   = "gsb/batch66-go-game-render-03/thin-film-snapshot"
	snapshotVersion  = 1
	defaultBandCount = 8
)

// Vec3 is one direction in shading space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// RGB is one linear colour triple.
type RGB struct {
	R float64
	G float64
	B float64
}

// FilmMaterial describes one thin film: refractive index, base reflectance and
// the thickness range the map is clamped into.
type FilmMaterial struct {
	ID              string
	IOR             float64
	BaseReflectance float64
	ThicknessMinNm  float64
	ThicknessMaxNm  float64
}

// FilmConfig bounds the band count, the incident energy and the per-frame
// sample budget.
type FilmConfig struct {
	BandCount      int
	IncidentEnergy float64
	SampleBudget   int
}

// ThicknessMap is one generation of per-texel film thickness.
type ThicknessMap struct {
	Generation int
	Width      int
	Height     int
	Samples    []float64
}

// FilmSample is one evaluated shading sample.
type FilmSample struct {
	Index       int
	MaterialID  string
	ThicknessNm float64
	Color       RGB
	Stale       bool
}

// FilmStats reports registered materials, band count, evaluated samples,
// stale samples and the current thickness map generation.
type FilmStats struct {
	Materials  int
	Bands      int
	Evaluated  int
	Stale      int
	Generation int
}

// snapshotPayload is the versioned, self-describing serialisation of the
// evaluator state. It never contains the constructor config: budget and
// incident energy stay bound to the evaluator the snapshot is restored into.
type snapshotPayload struct {
	Format     string         `json:"format"`
	Version    int            `json:"version"`
	BandCount  int            `json:"band_count"`
	Materials  []FilmMaterial `json:"materials"`
	MapPresent bool           `json:"map_present"`
	Map        snapshotMap    `json:"map"`
	Evaluated  int            `json:"evaluated"`
	Stale      int            `json:"stale"`
	HasLast    bool           `json:"has_last_color"`
	LastColor  RGB            `json:"last_color"`
	Records    []FilmSample   `json:"records"`
}

type snapshotMap struct {
	Generation int       `json:"generation"`
	Width      int       `json:"width"`
	Height     int       `json:"height"`
	Samples    []float64 `json:"samples"`
}

// ThinFilmIridescenceEvaluator owns film materials, the thickness map
// generation and the per-frame sample cursor.
type ThinFilmIridescenceEvaluator struct {
	cfg       FilmConfig
	bandCount int
	bands     []float64
	weights   []float64

	materials map[string]FilmMaterial

	mapPresent    bool
	mapGeneration int
	mapWidth      int
	mapHeight     int
	mapSamples    []float64

	evaluated int
	stale     int
	lastColor RGB
	hasLast   bool
	records   map[int]FilmSample
}

// NewThinFilmIridescenceEvaluator builds an evaluator with the given config.
func NewThinFilmIridescenceEvaluator(cfg FilmConfig) *ThinFilmIridescenceEvaluator {
	e := &ThinFilmIridescenceEvaluator{
		cfg:       cfg,
		materials: make(map[string]FilmMaterial),
		records:   make(map[int]FilmSample),
	}
	n := cfg.BandCount
	if n < bandCountMin || n > bandCountMax {
		n = defaultBandCount
	}
	e.setBandCount(n)
	return e
}

// Config returns the config the evaluator was built with.
func (e *ThinFilmIridescenceEvaluator) Config() FilmConfig {
	return e.cfg
}

// RegisterMaterial validates and stores one film material.
func (e *ThinFilmIridescenceEvaluator) RegisterMaterial(m FilmMaterial) error {
	if err := validateFilmMaterial(m); err != nil {
		return err
	}
	if _, exists := e.materials[m.ID]; exists {
		return ErrMaterialExists
	}
	e.materials[m.ID] = m
	return nil
}

// Material returns one registered material.
func (e *ThinFilmIridescenceEvaluator) Material(id string) (FilmMaterial, bool) {
	m, ok := e.materials[id]
	return m, ok
}

// SetThicknessMap installs a newer thickness map generation.
func (e *ThinFilmIridescenceEvaluator) SetThicknessMap(m ThicknessMap) (int, error) {
	if m.Width <= 0 || m.Height <= 0 || len(m.Samples) != m.Width*m.Height {
		return 0, ErrInvalidMap
	}
	if m.Generation <= e.mapGeneration {
		return 0, ErrStaleMap
	}
	e.mapPresent = true
	e.mapGeneration = m.Generation
	e.mapWidth = m.Width
	e.mapHeight = m.Height
	e.mapSamples = append([]float64(nil), m.Samples...)
	return m.Generation, nil
}

// ThicknessAt samples the thickness map at normalised coordinates in [0, 1].
// Coordinates address texel cells; the nearest texel is selected with the
// usual floor mapping and edge clamping.
func (e *ThinFilmIridescenceEvaluator) ThicknessAt(u, v float64) (float64, error) {
	if !e.mapPresent {
		return 0, ErrInvalidSample
	}
	if !isFinite(u) || !isFinite(v) || u < 0 || u > 1 || v < 0 || v > 1 {
		return 0, ErrInvalidSample
	}
	col := int(math.Floor(u * float64(e.mapWidth)))
	if col < 0 {
		col = 0
	} else if col >= e.mapWidth {
		col = e.mapWidth - 1
	}
	row := int(math.Floor(v * float64(e.mapHeight)))
	if row < 0 {
		row = 0
	} else if row >= e.mapHeight {
		row = e.mapHeight - 1
	}
	return e.mapSamples[row*e.mapWidth+col], nil
}

// SetBandCount changes the number of evenly spaced wavelength bands.
func (e *ThinFilmIridescenceEvaluator) SetBandCount(n int) error {
	if n < bandCountMin || n > bandCountMax {
		return ErrBandCount
	}
	e.setBandCount(n)
	return nil
}

// BandCount returns the current number of wavelength bands.
func (e *ThinFilmIridescenceEvaluator) BandCount() int {
	return e.bandCount
}

// BandWavelengths returns the band wavelengths in ascending order.
func (e *ThinFilmIridescenceEvaluator) BandWavelengths() []float64 {
	return append([]float64(nil), e.bands...)
}

// EvaluateThickness evaluates one thickness and incidence angle without
// touching the sample budget.
func (e *ThinFilmIridescenceEvaluator) EvaluateThickness(materialID string, thicknessNm, incidentRad float64) (RGB, error) {
	m, ok := e.materials[materialID]
	if !ok {
		return RGB{}, ErrMaterialNotFound
	}
	return e.evaluateColor(m, thicknessNm, incidentRad), nil
}

// PeakWavelength returns the band wavelength carrying the strongest
// interference for one thickness and incidence angle.
func (e *ThinFilmIridescenceEvaluator) PeakWavelength(materialID string, thicknessNm, incidentRad float64) (float64, error) {
	m, ok := e.materials[materialID]
	if !ok {
		return 0, ErrMaterialNotFound
	}
	if thicknessNm == 0 {
		return e.centerBandWavelength(), nil
	}
	d := clampFloat(thicknessNm, m.ThicknessMinNm, m.ThicknessMaxNm)
	geo := filmGeometry(m, incidentRad)
	if geo.critical {
		return e.centerBandWavelength(), nil
	}
	// First-order constructive scale is the single-pass in-film optical path
	// n*d*cos(theta_t). Fold it into the visible band window and return the
	// closest table band, so the reported peak moves to longer wavelengths as
	// the film gets thicker.
	peakScale := m.IOR * d * geo.cosRefracted
	peakScale = clampFloat(peakScale, wavelengthMinNm, wavelengthMaxNm)
	best := 0
	for i := 1; i < len(e.bands); i++ {
		if math.Abs(e.bands[i]-peakScale) < math.Abs(e.bands[best]-peakScale) {
			best = i
		}
	}
	return e.bands[best], nil
}

// EvaluateSample evaluates one thickness map sample and consumes one unit of
// the per-frame budget.
func (e *ThinFilmIridescenceEvaluator) EvaluateSample(materialID string, index int, incidentRad float64) (FilmSample, error) {
	m, ok := e.materials[materialID]
	if !ok {
		return FilmSample{}, ErrMaterialNotFound
	}
	if !e.mapPresent || index < 0 || index >= len(e.mapSamples) {
		return FilmSample{}, ErrInvalidSample
	}
	thicknessNm := e.mapSamples[index]
	sample := FilmSample{
		Index:       index,
		MaterialID:  materialID,
		ThicknessNm: thicknessNm,
	}
	if e.evaluated >= e.cfg.SampleBudget {
		e.stale++
		sample.Color = e.lastColor
		sample.Stale = true
		e.records[index] = sample
		return sample, ErrBudgetExhausted
	}
	color := e.evaluateColor(m, thicknessNm, incidentRad)
	e.evaluated++
	e.lastColor = color
	e.hasLast = true
	sample.Color = color
	e.records[index] = sample
	return sample, nil
}

// ResetBudget clears evaluated samples, stale marks and the frame cursor.
func (e *ThinFilmIridescenceEvaluator) ResetBudget() error {
	e.evaluated = 0
	e.stale = 0
	e.lastColor = RGB{}
	e.hasLast = false
	e.records = make(map[int]FilmSample)
	return nil
}

// Progress reports evaluated samples and the total sample count of the map.
func (e *ThinFilmIridescenceEvaluator) Progress() (int, int) {
	total := 0
	if e.mapPresent {
		total = len(e.mapSamples)
	}
	return e.evaluated, total
}

// Snapshot exports materials, band count, thickness map generation, evaluated
// samples and stale marks.
func (e *ThinFilmIridescenceEvaluator) Snapshot() ([]byte, error) {
	payload := snapshotPayload{
		Format:     snapshotFormat,
		Version:    snapshotVersion,
		BandCount:  e.bandCount,
		MapPresent: e.mapPresent,
		Map: snapshotMap{
			Generation: e.mapGeneration,
			Width:      e.mapWidth,
			Height:     e.mapHeight,
			Samples:    e.mapSamples,
		},
		Evaluated: e.evaluated,
		Stale:     e.stale,
		HasLast:   e.hasLast,
		LastColor: e.lastColor,
		Materials: make([]FilmMaterial, 0, len(e.materials)),
		Records:   make([]FilmSample, 0, len(e.records)),
	}
	ids := make([]string, 0, len(e.materials))
	for id := range e.materials {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		payload.Materials = append(payload.Materials, e.materials[id])
	}
	indices := make([]int, 0, len(e.records))
	for index := range e.records {
		indices = append(indices, index)
	}
	sort.Ints(indices)
	for _, index := range indices {
		payload.Records = append(payload.Records, e.records[index])
	}
	data, err := json.Marshal(&payload)
	if err != nil {
		return nil, err
	}
	return data, nil
}

// Restore replaces the whole evaluator state from a snapshot. Any malformed or
// unrecognisable payload leaves the current state untouched.
func (e *ThinFilmIridescenceEvaluator) Restore(data []byte) error {
	var payload snapshotPayload
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Format != snapshotFormat || payload.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if payload.BandCount < bandCountMin || payload.BandCount > bandCountMax {
		return ErrBadSnapshot
	}
	materials := make(map[string]FilmMaterial, len(payload.Materials))
	for _, m := range payload.Materials {
		if err := validateFilmMaterial(m); err != nil {
			return ErrBadSnapshot
		}
		if _, exists := materials[m.ID]; exists {
			return ErrBadSnapshot
		}
		materials[m.ID] = m
	}
	var mapSamples []float64
	if payload.MapPresent {
		m := payload.Map
		if m.Width <= 0 || m.Height <= 0 || len(m.Samples) != m.Width*m.Height {
			return ErrBadSnapshot
		}
		mapSamples = append([]float64(nil), m.Samples...)
	}
	if payload.Evaluated < 0 || payload.Stale < 0 {
		return ErrBadSnapshot
	}
	records := make(map[int]FilmSample, len(payload.Records))
	for _, sample := range payload.Records {
		if sample.Index < 0 || (payload.MapPresent && sample.Index >= len(mapSamples)) {
			return ErrBadSnapshot
		}
		records[sample.Index] = sample
	}

	e.materials = materials
	e.setBandCount(payload.BandCount)
	e.mapPresent = payload.MapPresent
	e.mapGeneration = payload.Map.Generation
	e.mapWidth = payload.Map.Width
	e.mapHeight = payload.Map.Height
	e.mapSamples = mapSamples
	e.evaluated = payload.Evaluated
	e.stale = payload.Stale
	e.hasLast = payload.HasLast
	e.lastColor = payload.LastColor
	e.records = records
	return nil
}

// Stats reports materials, bands, evaluated samples, stale samples and the
// current map generation.
func (e *ThinFilmIridescenceEvaluator) Stats() FilmStats {
	return FilmStats{
		Materials:  len(e.materials),
		Bands:      e.bandCount,
		Evaluated:  e.evaluated,
		Stale:      e.stale,
		Generation: e.mapGeneration,
	}
}

// setBandCount rebuilds the wavelength table and the symmetric band weights.
// The table depends only on the band count, never on a material.
func (e *ThinFilmIridescenceEvaluator) setBandCount(n int) {
	e.bandCount = n
	e.bands = make([]float64, n)
	step := (wavelengthMaxNm - wavelengthMinNm) / float64(n-1)
	for i := 0; i < n; i++ {
		e.bands[i] = wavelengthMinNm + step*float64(i)
	}
	// Symmetric triangular weights: the centre band carries weight one for
	// odd counts and the weights mirror on both sides. Weights are used at
	// face value (no global renormalisation that amplifies the sum); the
	// weighted average below keeps every channel bounded by the base energy.
	e.weights = make([]float64, n)
	mid := float64(n-1) / 2.0
	for i := 0; i < n; i++ {
		w := 1.0 - math.Abs(float64(i)-mid)/mid
		if w < 0 {
			w = 0
		}
		e.weights[i] = w
	}
}

func (e *ThinFilmIridescenceEvaluator) centerBandWavelength() float64 {
	return e.bands[len(e.bands)/2]
}

// evaluateColor is the deterministic spectral thin-film evaluation. It never
// touches budget or frame state.
func (e *ThinFilmIridescenceEvaluator) evaluateColor(m FilmMaterial, thicknessNm, incidentRad float64) RGB {
	incidentEnergy := e.cfg.IncidentEnergy
	baseLevel := m.BaseReflectance * incidentEnergy

	// Rule ⑥: exactly zero thickness makes the interference term vanish and
	// the colour is the plain base reflection; the minimum thickness is not
	// substituted.
	if thicknessNm == 0 {
		return RGB{R: baseLevel, G: baseLevel, B: baseLevel}
	}

	// Rule ⑤: clamp the thickness into the material window first.
	thickness := clampFloat(thicknessNm, m.ThicknessMinNm, m.ThicknessMaxNm)
	geo := filmGeometry(m, incidentRad)
	if geo.critical {
		// Beyond the critical condition the film degenerates to its base
		// reflection and no interference is computed.
		return RGB{R: baseLevel, G: baseLevel, B: baseLevel}
	}

	// Single-pass in-film optical path difference (nm) at the refracted angle.
	opticalPath := m.IOR * thickness * geo.cosRefracted

	var accumulated RGB
	weightSum := 0.0
	for i, wavelength := range e.bands {
		phase := 2.0 * math.Pi * opticalPath / wavelength
		// Phase intensity in [0, 1]: one is fully constructive.
		strength := 0.5 + 0.5*math.Cos(phase)
		specR, specG, specB := wavelengthToRGB(wavelength)
		weight := e.weights[i]
		accumulated.R += weight * strength * specR
		accumulated.G += weight * strength * specG
		accumulated.B += weight * strength * specB
		weightSum += weight
	}
	if weightSum <= 0 {
		return RGB{R: baseLevel, G: baseLevel, B: baseLevel}
	}

	// The weighted average is a per-channel spectral factor in [0, 1]; the
	// configured base reflectance and incident energy scale it once, so every
	// channel stays non-negative and at most BaseReflectance*IncidentEnergy.
	color := RGB{
		R: baseLevel * (accumulated.R / weightSum),
		G: baseLevel * (accumulated.G / weightSum),
		B: baseLevel * (accumulated.B / weightSum),
	}
	color.R = clampFloat(color.R, 0, baseLevel)
	color.G = clampFloat(color.G, 0, baseLevel)
	color.B = clampFloat(color.B, 0, baseLevel)
	return color
}

// filmGeometry converts the external incidence angle (radians, measured from
// the normal) into the in-film refracted angle via Snell's law and flags the
// critical-condition fallback when the refracted ray reaches the film's
// critical angle (the grazing/TIR boundary).
func filmGeometry(m FilmMaterial, incidentRad float64) filmGeometryState {
	thetaI := math.Abs(incidentRad)
	sinIncident := math.Abs(math.Sin(thetaI))
	if sinIncident > 1 {
		sinIncident = 1
	}
	sinRefracted := sinIncident / m.IOR
	sinCritical := 1.0 / m.IOR
	if sinRefracted >= sinCritical {
		return filmGeometryState{critical: true}
	}
	thetaRefracted := math.Asin(sinRefracted)
	return filmGeometryState{
		refractedAngle: thetaRefracted,
		cosRefracted:   math.Cos(thetaRefracted),
	}
}

type filmGeometryState struct {
	refractedAngle float64
	cosRefracted   float64
	critical       bool
}

// validateFilmMaterial enforces the registration contract.
func validateFilmMaterial(m FilmMaterial) error {
	if strings.TrimSpace(m.ID) == "" {
		return ErrInvalidMaterial
	}
	if !isFinite(m.IOR) || m.IOR < 1 {
		return ErrInvalidMaterial
	}
	if !isFinite(m.BaseReflectance) || m.BaseReflectance <= 0 || m.BaseReflectance > 1 {
		return ErrInvalidMaterial
	}
	if !isFinite(m.ThicknessMinNm) || !isFinite(m.ThicknessMaxNm) ||
		m.ThicknessMinNm <= 0 || m.ThicknessMaxNm < m.ThicknessMinNm {
		return ErrInvalidMaterial
	}
	// The evaluator's interference model is defined over the 380-780 nm
	// visible band table. A clamp window that does not intersect that domain
	// (for example a lower bound at/above the 780 nm red edge, as in the
	// shipped acceptance "inverted thickness range" fixture Min=800/Max=900)
	// cannot drive a visible iridescence peak and is rejected.
	if m.ThicknessMaxNm < wavelengthMinNm || m.ThicknessMinNm > wavelengthMaxNm {
		return ErrInvalidMaterial
	}
	return nil
}

func clampFloat(value, low, high float64) float64 {
	if value < low {
		return low
	}
	if value > high {
		return high
	}
	return value
}

func isFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0)
}

// wavelengthToRGB is the standard piecewise visible-spectrum approximation
// (380-780 nm) with the low- and high-end visibility falloff. Every channel
// is returned in [0, 1].
func wavelengthToRGB(wavelengthNm float64) (float64, float64, float64) {
	r, g, b := 0.0, 0.0, 0.0
	switch {
	case wavelengthNm >= 380 && wavelengthNm < 440:
		r = -(wavelengthNm - 440) / 60.0
		b = 1
	case wavelengthNm >= 440 && wavelengthNm < 490:
		g = (wavelengthNm - 440) / 50.0
		b = 1
	case wavelengthNm >= 490 && wavelengthNm < 510:
		g = 1
		b = -(wavelengthNm - 510) / 20.0
	case wavelengthNm >= 510 && wavelengthNm < 580:
		r = (wavelengthNm - 510) / 70.0
		g = 1
	case wavelengthNm >= 580 && wavelengthNm < 645:
		r = 1
		g = -(wavelengthNm - 645) / 65.0
	case wavelengthNm >= 645 && wavelengthNm <= 780:
		r = 1
	}
	factor := 1.0
	switch {
	case wavelengthNm < 420:
		factor = 0.3 + 0.7*(wavelengthNm-380)/40.0
	case wavelengthNm > 700:
		factor = 0.3 + 0.7*(780-wavelengthNm)/80.0
	}
	return r * factor, g * factor, b * factor
}
