package task

import "errors"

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

// ThinFilmIridescenceEvaluator owns film materials, the thickness map
// generation and the per-frame sample cursor.
type ThinFilmIridescenceEvaluator struct {
	cfg FilmConfig
}

// NewThinFilmIridescenceEvaluator builds an evaluator with the given config.
func NewThinFilmIridescenceEvaluator(cfg FilmConfig) *ThinFilmIridescenceEvaluator {
	return &ThinFilmIridescenceEvaluator{cfg: cfg}
}

// Config returns the config the evaluator was built with.
func (e *ThinFilmIridescenceEvaluator) Config() FilmConfig {
	return e.cfg
}

// RegisterMaterial validates and stores one film material.
func (e *ThinFilmIridescenceEvaluator) RegisterMaterial(m FilmMaterial) error {
	return errNotImplemented
}

// Material returns one registered material.
func (e *ThinFilmIridescenceEvaluator) Material(id string) (FilmMaterial, bool) {
	return FilmMaterial{}, false
}

// SetThicknessMap installs a newer thickness map generation.
func (e *ThinFilmIridescenceEvaluator) SetThicknessMap(m ThicknessMap) (int, error) {
	return 0, errNotImplemented
}

// ThicknessAt samples the thickness map at normalised coordinates in [0, 1].
func (e *ThinFilmIridescenceEvaluator) ThicknessAt(u, v float64) (float64, error) {
	return 0, errNotImplemented
}

// SetBandCount changes the number of evenly spaced wavelength bands.
func (e *ThinFilmIridescenceEvaluator) SetBandCount(n int) error {
	return errNotImplemented
}

// BandCount returns the current number of wavelength bands.
func (e *ThinFilmIridescenceEvaluator) BandCount() int {
	return 0
}

// BandWavelengths returns the band wavelengths in ascending order.
func (e *ThinFilmIridescenceEvaluator) BandWavelengths() []float64 {
	return nil
}

// EvaluateThickness evaluates one thickness and incidence angle without
// touching the sample budget.
func (e *ThinFilmIridescenceEvaluator) EvaluateThickness(materialID string, thicknessNm, incidentRad float64) (RGB, error) {
	return RGB{}, errNotImplemented
}

// PeakWavelength returns the band wavelength carrying the strongest
// interference for one thickness and incidence angle.
func (e *ThinFilmIridescenceEvaluator) PeakWavelength(materialID string, thicknessNm, incidentRad float64) (float64, error) {
	return 0, errNotImplemented
}

// EvaluateSample evaluates one thickness map sample and consumes one unit of
// the per-frame budget.
func (e *ThinFilmIridescenceEvaluator) EvaluateSample(materialID string, index int, incidentRad float64) (FilmSample, error) {
	return FilmSample{}, errNotImplemented
}

// ResetBudget clears evaluated samples, stale marks and the frame cursor.
func (e *ThinFilmIridescenceEvaluator) ResetBudget() error {
	return errNotImplemented
}

// Progress reports evaluated samples and the total sample count of the map.
func (e *ThinFilmIridescenceEvaluator) Progress() (int, int) {
	return 0, 0
}

// Snapshot exports materials, band count, thickness map generation, evaluated
// samples and stale marks.
func (e *ThinFilmIridescenceEvaluator) Snapshot() ([]byte, error) {
	return nil, errNotImplemented
}

// Restore replaces the whole evaluator state from a snapshot.
func (e *ThinFilmIridescenceEvaluator) Restore(data []byte) error {
	return errNotImplemented
}

// Stats reports materials, bands, evaluated samples, stale samples and the
// current map generation.
func (e *ThinFilmIridescenceEvaluator) Stats() FilmStats {
	return FilmStats{}
}
