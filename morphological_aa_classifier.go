package task

import (
	"encoding/json"
	"errors"
	"math"
	"sync"
)

// Errors reported while loading planes, classifying luma edges and exchanging
// snapshots.
var (
	ErrInvalidFrame     = errors.New("invalid aa frame")
	ErrNoFrame          = errors.New("aa frame not begun")
	ErrNoLuma           = errors.New("luma plane missing")
	ErrInvalidLuma      = errors.New("invalid luma plane")
	ErrNoColor          = errors.New("color plane missing")
	ErrInvalidColor     = errors.New("invalid color plane")
	ErrNoClassification = errors.New("edge classification missing")
	ErrInputLocked      = errors.New("aa input locked")
	ErrBadSnapshot      = errors.New("malformed aa snapshot")
)

// AaConfig carries the luma threshold, blend weight bound, maximum blend
// distance and per-frame edge segment budget.
type AaConfig struct {
	LumaThreshold    float64
	BlendCapFactor   float64
	MaxBlendDistance int
	MaxSegments      int
}

// RGB is one linear color sample.
type RGB struct {
	R float64
	G float64
	B float64
}

// AaEndpoint is one luma local extremum used as an edge endpoint.
type AaEndpoint struct {
	X        int
	Y        int
	Luma     float64
	Polarity int
}

// EdgeSegment is one classified run of pixels between two endpoints.
type EdgeSegment struct {
	Horizontal bool
	Row        int
	From       int
	To         int
	Pattern    string
	StartColor RGB
	EndColor   RGB
}

// AaStats reports the current frame, classified segments, skipped segments and
// blended pixels.
type AaStats struct {
	FrameID   int
	Segments  int
	Skipped   int
	Blended   int
	Unchanged int
}

// aaSnapshotMagic tags every serialized classifier state.
const aaSnapshotMagic = "gsb-batch66-go-game-render-06-aa-snapshot"

// aaSnapshot is the versioned, self-contained payload exchanged by Snapshot
// and Restore. It intentionally mirrors every piece of state required to
// resume blending after a restore.
type aaSnapshot struct {
	Magic      string        `json:"magic"`
	Version    int           `json:"version"`
	Cfg        AaConfig      `json:"cfg"`
	Begun      bool          `json:"begun"`
	Locked     bool          `json:"locked"`
	Classified bool          `json:"classified"`
	FrameID    int           `json:"frame_id"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	Luma       []float64     `json:"luma"`
	Colors     []RGB         `json:"colors"`
	Segments   []EdgeSegment `json:"segments"`
	Weights    []float64     `json:"weights"`
	WeightSeg  []int         `json:"weight_seg"`
	Result     []RGB         `json:"result"`
	Blended    int           `json:"blended"`
	Skipped    int           `json:"skipped"`
}

// MorphologicalAaClassifier owns the luma plane, color plane, endpoint table,
// coverage weights and committed pixels of one frame.
type MorphologicalAaClassifier struct {
	cfg AaConfig
	mu  sync.Mutex

	begun      bool
	locked     bool
	classified bool
	frameID    int
	width      int
	height     int

	luma   []float64
	colors []RGB

	segments  []EdgeSegment
	weights   []float64
	weightSeg []int

	result  []RGB
	blended int
	skipped int
}

// NewMorphologicalAaClassifier builds an empty classifier with the given
// limits.
func NewMorphologicalAaClassifier(cfg AaConfig) *MorphologicalAaClassifier {
	return &MorphologicalAaClassifier{cfg: cfg}
}

// Config returns the limits the classifier was built with.
func (c *MorphologicalAaClassifier) Config() AaConfig {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cfg
}

// BeginFrame opens one frame and clears the per-frame planes and results.
// Invalid geometry leaves the previous frame untouched.
func (c *MorphologicalAaClassifier) BeginFrame(frameID, width, height int) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if frameID < 0 || width <= 0 || height <= 0 {
		return ErrInvalidFrame
	}

	c.begun = true
	c.locked = false
	c.classified = false
	c.frameID = frameID
	c.width = width
	c.height = height
	c.luma = nil
	c.colors = nil
	c.segments = nil
	c.weights = nil
	c.weightSeg = nil
	c.result = nil
	c.blended = 0
	c.skipped = 0
	return nil
}

// SetLuma stores the luma plane of the current frame.
func (c *MorphologicalAaClassifier) SetLuma(luma []float64) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.begun {
		return ErrNoFrame
	}
	if c.locked {
		return ErrInputLocked
	}
	count := c.width * c.height
	if len(luma) != count {
		return ErrInvalidLuma
	}

	plane := make([]float64, count)
	for i, value := range luma {
		if !aaUnitFinite(value) {
			return ErrInvalidLuma
		}
		plane[i] = value
	}
	c.luma = plane
	return nil
}

// SetColor stores the color plane of the current frame.
func (c *MorphologicalAaClassifier) SetColor(colors []RGB) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.begun {
		return ErrNoFrame
	}
	if c.locked {
		return ErrInputLocked
	}
	count := c.width * c.height
	if len(colors) != count {
		return ErrInvalidColor
	}

	plane := make([]RGB, count)
	for i, color := range colors {
		if !aaUnitFinite(color.R) || !aaUnitFinite(color.G) || !aaUnitFinite(color.B) {
			return ErrInvalidColor
		}
		plane[i] = color
	}
	c.colors = plane
	return nil
}

// Classify finds horizontal and vertical edge endpoints, classifies the runs
// between them and computes per-pixel coverage weights. The result is cached so
// repeated calls return the same segment table.
func (c *MorphologicalAaClassifier) Classify() ([]EdgeSegment, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.begun {
		return nil, ErrNoFrame
	}
	if c.luma == nil {
		return nil, ErrNoLuma
	}
	if c.classified {
		return cloneEdgeSegments(c.segments), nil
	}

	c.locked = true
	segments, weights, weightSeg, skipped := c.buildClassification()
	c.segments = segments
	c.weights = weights
	c.weightSeg = weightSeg
	c.skipped = skipped
	c.classified = true
	return cloneEdgeSegments(segments), nil
}

// Blend applies the coverage weights to the color plane and commits the
// resulting complete plane. Every call recomputes from the original colors, so
// repeated blends never accumulate.
func (c *MorphologicalAaClassifier) Blend() ([]RGB, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.begun {
		return nil, ErrNoFrame
	}
	if !c.classified {
		return nil, ErrNoClassification
	}
	count := c.width * c.height
	if c.colors == nil || len(c.colors) != count {
		return nil, ErrNoColor
	}

	output := make([]RGB, count)
	copy(output, c.colors)

	blended := 0
	for index, weight := range c.weights {
		if weight <= 0 {
			continue
		}
		segmentIndex := c.weightSeg[index]
		if segmentIndex < 0 || segmentIndex >= len(c.segments) {
			continue
		}
		segment := c.segments[segmentIndex]

		var position float64
		if segment.Horizontal {
			x := index - segment.Row*c.width
			position = float64(x-segment.From) / float64(segment.To-segment.From)
		} else {
			y := index / c.width
			position = float64(y-segment.From) / float64(segment.To-segment.From)
		}

		mixed := RGB{
			R: segment.StartColor.R*(1-position) + segment.EndColor.R*position,
			G: segment.StartColor.G*(1-position) + segment.EndColor.G*position,
			B: segment.StartColor.B*(1-position) + segment.EndColor.B*position,
		}
		base := c.colors[index]
		output[index] = RGB{
			R: base.R*(1-weight) + mixed.R*weight,
			G: base.G*(1-weight) + mixed.G*weight,
			B: base.B*(1-weight) + mixed.B*weight,
		}
		blended++
	}

	c.result = output
	c.blended = blended
	return cloneRGBPlane(output), nil
}

// Pixel returns one committed pixel of the current frame. Coordinates outside
// the frame or before the first successful Blend report ok=false.
func (c *MorphologicalAaClassifier) Pixel(x, y int) (RGB, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.begun || c.result == nil {
		return RGB{}, false
	}
	if x < 0 || y < 0 || x >= c.width || y >= c.height {
		return RGB{}, false
	}
	return c.result[y*c.width+x], true
}

// Stats reports the current frame, segments, skips and blend coverage.
func (c *MorphologicalAaClassifier) Stats() AaStats {
	c.mu.Lock()
	defer c.mu.Unlock()
	count := c.width * c.height
	unchanged := count - c.blended
	if unchanged < 0 {
		unchanged = 0
	}
	return AaStats{
		FrameID:   c.frameID,
		Segments:  len(c.segments),
		Skipped:   c.skipped,
		Blended:   c.blended,
		Unchanged: unchanged,
	}
}

// Snapshot exports the config, planes, endpoint-derived segment table, weight
// table and committed pixels as one versioned payload.
func (c *MorphologicalAaClassifier) Snapshot() ([]byte, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	payload := aaSnapshot{
		Magic:      aaSnapshotMagic,
		Version:    1,
		Cfg:        c.cfg,
		Begun:      c.begun,
		Locked:     c.locked,
		Classified: c.classified,
		FrameID:    c.frameID,
		Width:      c.width,
		Height:     c.height,
		Luma:       c.luma,
		Colors:     c.colors,
		Segments:   c.segments,
		Weights:    c.weights,
		WeightSeg:  c.weightSeg,
		Result:     c.result,
		Blended:    c.blended,
		Skipped:    c.skipped,
	}
	return json.Marshal(&payload)
}

// Restore replaces the whole classifier state from a snapshot. Any unrecognized
// or inconsistent payload returns ErrBadSnapshot and leaves the receiver
// untouched.
func (c *MorphologicalAaClassifier) Restore(data []byte) error {
	var payload aaSnapshot
	if len(data) == 0 {
		return ErrBadSnapshot
	}
	if err := json.Unmarshal(data, &payload); err != nil {
		return ErrBadSnapshot
	}
	if payload.Magic != aaSnapshotMagic || payload.Version != 1 {
		return ErrBadSnapshot
	}
	if payload.Begun {
		if payload.FrameID < 0 || payload.Width <= 0 || payload.Height <= 0 {
			return ErrBadSnapshot
		}
		count := payload.Width * payload.Height
		if len(payload.Luma) != 0 && len(payload.Luma) != count {
			return ErrBadSnapshot
		}
		if len(payload.Colors) != 0 && len(payload.Colors) != count {
			return ErrBadSnapshot
		}
		if len(payload.Weights) != 0 && len(payload.Weights) != count {
			return ErrBadSnapshot
		}
		if len(payload.WeightSeg) != 0 && len(payload.WeightSeg) != count {
			return ErrBadSnapshot
		}
		if len(payload.Result) != 0 && len(payload.Result) != count {
			return ErrBadSnapshot
		}
		for _, segment := range payload.Segments {
			if segment.From < 0 || segment.To < segment.From {
				return ErrBadSnapshot
			}
			switch segment.Pattern {
			case "Z", "U", "L":
			default:
				return ErrBadSnapshot
			}
			if segment.Horizontal {
				if segment.Row < 0 || segment.Row >= payload.Height ||
					segment.From >= payload.Width || segment.To >= payload.Width {
					return ErrBadSnapshot
				}
			} else {
				if segment.Row < 0 || segment.Row >= payload.Width ||
					segment.From >= payload.Height || segment.To >= payload.Height {
					return ErrBadSnapshot
				}
			}
		}
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	c.cfg = payload.Cfg
	c.begun = payload.Begun
	c.locked = payload.Locked
	c.classified = payload.Classified
	c.frameID = payload.FrameID
	c.width = payload.Width
	c.height = payload.Height
	c.luma = payload.Luma
	c.colors = payload.Colors
	c.segments = payload.Segments
	c.weights = payload.Weights
	c.weightSeg = payload.WeightSeg
	c.result = payload.Result
	c.blended = payload.Blended
	c.skipped = payload.Skipped
	return nil
}

// Reset drops the current frame and results but keeps the config.
func (c *MorphologicalAaClassifier) Reset() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.begun = false
	c.locked = false
	c.classified = false
	c.frameID = 0
	c.width = 0
	c.height = 0
	c.luma = nil
	c.colors = nil
	c.segments = nil
	c.weights = nil
	c.weightSeg = nil
	c.result = nil
	c.blended = 0
	c.skipped = 0
}

// buildClassification enumerates every candidate segment in the fixed global
// order (horizontal rows top-to-bottom with endpoints left-to-right, then
// vertical columns left-to-right with endpoints top-to-bottom), applies the
// segment budget and computes the final per-pixel weights with horizontal
// coverage taking precedence over vertical coverage.
func (c *MorphologicalAaClassifier) buildClassification() ([]EdgeSegment, []float64, []int, int) {
	width := c.width
	height := c.height
	count := width * height

	candidates := make([]EdgeSegment, 0)
	for y := 0; y < height; y++ {
		endpoints := c.horizontalEndpoints(y)
		for i := 0; i+1 < len(endpoints); i++ {
			candidates = append(candidates, c.makeSegment(true, endpoints[i], endpoints[i+1]))
		}
	}
	for x := 0; x < width; x++ {
		endpoints := c.verticalEndpoints(x)
		for i := 0; i+1 < len(endpoints); i++ {
			candidates = append(candidates, c.makeSegment(false, endpoints[i], endpoints[i+1]))
		}
	}

	limit := c.cfg.MaxSegments
	if limit < 0 || limit > len(candidates) {
		limit = len(candidates)
	}
	skipped := len(candidates) - limit
	segments := make([]EdgeSegment, limit)
	copy(segments, candidates[:limit])

	weights := make([]float64, count)
	owner := make([]int, count)
	for i := range owner {
		owner[i] = -1
	}

	maxDistance := c.cfg.MaxBlendDistance
	capFactor := c.cfg.BlendCapFactor

	for segmentIndex := range segments {
		segment := segments[segmentIndex]
		if segment.Horizontal {
			y := segment.Row
			for x := segment.From; x <= segment.To; x++ {
				index := y*width + x
				if owner[index] == -1 {
					owner[index] = segmentIndex
				}

				distance := x - segment.From
				if tail := segment.To - x; tail < distance {
					distance = tail
				}
				if distance == 0 || maxDistance <= 0 || distance > maxDistance {
					continue
				}
				weight := aaClampUnit(float64(distance) / float64(maxDistance) * capFactor)
				if weight <= 0 {
					continue
				}
				if weights[index] == 0 {
					weights[index] = weight
					owner[index] = segmentIndex
				}
			}
			continue
		}

		x := segment.Row
		for y := segment.From; y <= segment.To; y++ {
			index := y*width + x
			if owner[index] != -1 {
				// The horizontal pass already claims this pixel; the vertical
				// segment must skip it so a pixel blends at most once.
				continue
			}
			owner[index] = segmentIndex

			distance := y - segment.From
			if tail := segment.To - y; tail < distance {
				distance = tail
			}
			if distance == 0 || maxDistance <= 0 || distance > maxDistance {
				continue
			}
			weight := aaClampUnit(float64(distance) / float64(maxDistance) * capFactor)
			if weight <= 0 {
				continue
			}
			weights[index] = weight
		}
	}

	return segments, weights, owner, skipped
}

// horizontalEndpoints returns the endpoints of one row ordered by column.
// Interior pixels qualify when both adjacent scan slopes exceed the threshold
// in magnitude and point in opposite directions (a strict extremum). A frame
// border pixel is registered as an endpoint when its single inward gap is
// strictly above the threshold, which makes boundary-clipped L segments
// representable.
func (c *MorphologicalAaClassifier) horizontalEndpoints(y int) []AaEndpoint {
	width := c.width
	luma := c.luma
	threshold := c.cfg.LumaThreshold
	rowStart := y * width

	endpoints := make([]AaEndpoint, 0)
	for x := 0; x < width; x++ {
		index := rowStart + x
		if x == 0 || x == width-1 {
			if width < 2 {
				continue
			}
			neighbor := index + 1
			if x == width-1 {
				neighbor = index - 1
			}
			gap := luma[index] - luma[neighbor]
			if math.Abs(gap) > threshold {
				polarity := 1
				if gap < 0 {
					polarity = -1
				}
				endpoints = append(endpoints, AaEndpoint{X: x, Y: y, Luma: luma[index], Polarity: polarity})
			}
			continue
		}

		slopeIn := luma[index] - luma[index-1]
		slopeOut := luma[index+1] - luma[index]
		if aaOppositeStrong(slopeIn, slopeOut, threshold) {
			polarity := 1
			if slopeIn < 0 {
				polarity = -1
			}
			endpoints = append(endpoints, AaEndpoint{X: x, Y: y, Luma: luma[index], Polarity: polarity})
		}
	}
	return endpoints
}

// verticalEndpoints returns the endpoints of one column ordered by row.
func (c *MorphologicalAaClassifier) verticalEndpoints(x int) []AaEndpoint {
	height := c.height
	width := c.width
	luma := c.luma
	threshold := c.cfg.LumaThreshold

	endpoints := make([]AaEndpoint, 0)
	for y := 0; y < height; y++ {
		index := y*width + x
		if y == 0 || y == height-1 {
			if height < 2 {
				continue
			}
			neighbor := index + width
			if y == height-1 {
				neighbor = index - width
			}
			gap := luma[index] - luma[neighbor]
			if math.Abs(gap) > threshold {
				polarity := 1
				if gap < 0 {
					polarity = -1
				}
				endpoints = append(endpoints, AaEndpoint{X: x, Y: y, Luma: luma[index], Polarity: polarity})
			}
			continue
		}

		slopeIn := luma[index] - luma[index-width]
		slopeOut := luma[index+width] - luma[index]
		if aaOppositeStrong(slopeIn, slopeOut, threshold) {
			polarity := 1
			if slopeIn < 0 {
				polarity = -1
			}
			endpoints = append(endpoints, AaEndpoint{X: x, Y: y, Luma: luma[index], Polarity: polarity})
		}
	}
	return endpoints
}

// makeSegment builds one classified segment between two consecutive endpoints,
// attaching the endpoint colors when a color plane is available.
func (c *MorphologicalAaClassifier) makeSegment(horizontal bool, start, end AaEndpoint) EdgeSegment {
	pattern := "U"
	if start.Polarity != end.Polarity {
		pattern = "Z"
	}

	boundary := false
	if horizontal {
		boundary = start.X == 0 || end.X == 0 || start.X == c.width-1 || end.X == c.width-1
	} else {
		boundary = start.Y == 0 || end.Y == 0 || start.Y == c.height-1 || end.Y == c.height-1
	}
	if boundary {
		pattern = "L"
	}

	segment := EdgeSegment{Horizontal: horizontal, Pattern: pattern}
	if horizontal {
		segment.Row = start.Y
		segment.From = start.X
		segment.To = end.X
	} else {
		segment.Row = start.X
		segment.From = start.Y
		segment.To = end.Y
	}

	if c.colors != nil && len(c.colors) == c.width*c.height {
		startIndex := start.Y*c.width + start.X
		endIndex := end.Y*c.width + end.X
		segment.StartColor = c.colors[startIndex]
		segment.EndColor = c.colors[endIndex]
	}
	return segment
}

// aaOppositeStrong reports whether two consecutive scan slopes both exceed the
// threshold in magnitude and reverse direction (a strict local extremum).
func aaOppositeStrong(slopeIn, slopeOut, threshold float64) bool {
	if math.Abs(slopeIn) <= threshold || math.Abs(slopeOut) <= threshold {
		return false
	}
	return (slopeIn > 0 && slopeOut < 0) || (slopeIn < 0 && slopeOut > 0)
}

// aaUnitFinite reports whether value is a finite number inside [0, 1].
func aaUnitFinite(value float64) bool {
	return !math.IsNaN(value) && !math.IsInf(value, 0) && value >= 0 && value <= 1
}

// aaClampUnit clamps a weight into the closed unit interval.
func aaClampUnit(value float64) float64 {
	if math.IsNaN(value) {
		return 0
	}
	if value > 1 {
		return 1
	}
	if value < 0 {
		return 0
	}
	return value
}

func cloneEdgeSegments(segments []EdgeSegment) []EdgeSegment {
	if segments == nil {
		return nil
	}
	cloned := make([]EdgeSegment, len(segments))
	copy(cloned, segments)
	return cloned
}

func cloneRGBPlane(colors []RGB) []RGB {
	if colors == nil {
		return nil
	}
	cloned := make([]RGB, len(colors))
	copy(cloned, colors)
	return cloned
}
