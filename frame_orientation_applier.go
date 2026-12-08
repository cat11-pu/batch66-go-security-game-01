package task

import (
	"encoding/json"
	"errors"
	"sync"
)

// Errors reported while validating frames and while driving a reordering run.
var (
	ErrInvalidFrame  = errors.New("invalid frame")
	ErrBadRotation   = errors.New("unsupported rotation")
	ErrFrameBudget   = errors.New("frame budget exceeded")
	ErrNoActiveJob   = errors.New("no active job")
	ErrJobIncomplete = errors.New("job incomplete")
	ErrJobInUse      = errors.New("job already active")
	ErrBadSnapshot   = errors.New("malformed orientation snapshot")
)

const (
	snapshotMagic   = "gsb/batch66-go-game-av-06/frame-orientation-snapshot"
	snapshotVersion = 1
)

// OrientationConfig bounds one reordering run. A non-positive MaxPixels means
// the target size is not bounded.
type OrientationConfig struct {
	MaxPixels int
}

// Plane is one image plane with explicit geometry. Pixels are stored row by
// row, and Stride is the distance between the first bytes of two rows.
type Plane struct {
	Width  int
	Height int
	Stride int
	Pixels []byte
}

// Frame is one decoded frame together with the orientation metadata carried by
// the container. Planes[0] is luma, Planes[1] and Planes[2] are chroma.
type Frame struct {
	Width    int
	Height   int
	Rotation int
	Mirror   bool
	Planes   [3]Plane
}

// OrientationStats reports what the applier has done so far.
type OrientationStats struct {
	Applied     int
	Rejected    int
	Resumed     int
	Cleared     int
	RowsWritten int
}

// FrameOrientationApplier reorders luma and chroma planes according to the
// rotation angle and mirror flag of a frame, then clears that metadata on the
// produced frame.
type FrameOrientationApplier struct {
	cfg   OrientationConfig
	mu    sync.Mutex
	job   *orientationJob
	stats OrientationStats
}

// orientationJob holds the in-flight row-by-row reordering state. The source
// frame is a private deep copy so caller mutations cannot perturb the run and
// the state is self-contained for snapshots.
type orientationJob struct {
	src     *Frame
	dst     *Frame
	done    int
	total   int
	resumed bool
}

// NewFrameOrientationApplier builds an applier with the given budget.
func NewFrameOrientationApplier(cfg OrientationConfig) *FrameOrientationApplier {
	return &FrameOrientationApplier{cfg: cfg}
}

// Config returns the limits the applier was built with.
func (a *FrameOrientationApplier) Config() OrientationConfig {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.cfg
}

func validRotation(rotation int) bool {
	switch rotation {
	case 0, 90, 180, 270:
		return true
	default:
		return false
	}
}

// TargetSize returns the width and height of the reordered frame for the given
// source geometry and rotation angle. Quarter turns swap width and height;
// half and identity turns keep them.
func (a *FrameOrientationApplier) TargetSize(width, height, rotation int) (int, int, error) {
	return targetSize(width, height, rotation)
}

func targetSize(width, height, rotation int) (int, int, error) {
	if width <= 0 || height <= 0 {
		return 0, 0, ErrInvalidFrame
	}
	if !validRotation(rotation) {
		return 0, 0, ErrBadRotation
	}
	if rotation == 90 || rotation == 270 {
		return height, width, nil
	}
	return width, height, nil
}

// Validate checks the frame geometry and orientation metadata. Every plane
// must carry a stride no smaller than its width and a pixel buffer covering
// stride times height.
func (a *FrameOrientationApplier) Validate(frame *Frame) error {
	return validateFrame(frame)
}

func validateFrame(frame *Frame) error {
	if frame == nil {
		return ErrInvalidFrame
	}
	if frame.Width <= 0 || frame.Height <= 0 {
		return ErrInvalidFrame
	}
	if !validRotation(frame.Rotation) {
		return ErrBadRotation
	}
	for i := range frame.Planes {
		plane := &frame.Planes[i]
		if plane.Width <= 0 || plane.Height <= 0 {
			return ErrInvalidFrame
		}
		if plane.Stride < plane.Width {
			return ErrInvalidFrame
		}
		required := plane.Stride * plane.Height
		if required < 0 || len(plane.Pixels) < required {
			return ErrInvalidFrame
		}
	}
	return nil
}

// SetRotation replaces the rotation metadata of a frame. Only 0, 90, 180 and
// 270 are accepted; a rejected update leaves the current value untouched.
func (a *FrameOrientationApplier) SetRotation(frame *Frame, rotation int) error {
	if frame == nil {
		return ErrInvalidFrame
	}
	if !validRotation(rotation) {
		return ErrBadRotation
	}
	frame.Rotation = rotation
	return nil
}

// SetMirror replaces the horizontal mirror flag of a frame.
func (a *FrameOrientationApplier) SetMirror(frame *Frame, mirror bool) error {
	if frame == nil {
		return ErrInvalidFrame
	}
	frame.Mirror = mirror
	return nil
}

// ClearMetadata zeroes the rotation angle and mirror flag of a frame.
func (a *FrameOrientationApplier) ClearMetadata(frame *Frame) error {
	if frame == nil {
		return ErrInvalidFrame
	}
	frame.Rotation = 0
	frame.Mirror = false
	return nil
}

// mapSourcePixel is the single deterministic source-to-target mapping used by
// every plane. Rotation is clockwise: 90 sends the source top-left corner to
// the target top-right, 180 reverses both axes and 270 sends the source
// top-left to the target bottom-left. Horizontal mirror is applied afterwards
// and only flips the target column.
func mapSourcePixel(x, y, sourceWidth, sourceHeight, rotation int, mirror bool) (destX, destY, destWidth, destHeight int) {
	var rotatedX, rotatedY, rotatedWidth, rotatedHeight int
	switch rotation {
	case 90:
		rotatedX = sourceHeight - 1 - y
		rotatedY = x
		rotatedWidth = sourceHeight
		rotatedHeight = sourceWidth
	case 180:
		rotatedX = sourceWidth - 1 - x
		rotatedY = sourceHeight - 1 - y
		rotatedWidth = sourceWidth
		rotatedHeight = sourceHeight
	case 270:
		rotatedX = y
		rotatedY = sourceWidth - 1 - x
		rotatedWidth = sourceHeight
		rotatedHeight = sourceWidth
	default:
		rotatedX = x
		rotatedY = y
		rotatedWidth = sourceWidth
		rotatedHeight = sourceHeight
	}
	if mirror {
		rotatedX = rotatedWidth - 1 - rotatedX
	}
	return rotatedX, rotatedY, rotatedWidth, rotatedHeight
}

// chromaTargetSize derives the target chroma grid from the target luma grid:
// chroma is half the luma resolution with even alignment and at least one
// sample per dimension.
func chromaTargetSize(targetLumaWidth, targetLumaHeight int) (int, int) {
	width := targetLumaWidth / 2
	height := targetLumaHeight / 2
	if width < 1 {
		width = 1
	}
	if height < 1 {
		height = 1
	}
	return width, height
}

// reorderPlane maps one plane with the shared orientation mapping into a tight
// target plane whose stride equals the target width.
func reorderPlane(source *Plane, rotation int, mirror bool) Plane {
	targetWidth, targetHeight := source.Width, source.Height
	if rotation == 90 || rotation == 270 {
		targetWidth, targetHeight = source.Height, source.Width
	}
	destination := Plane{
		Width:  targetWidth,
		Height: targetHeight,
		Stride: targetWidth,
		Pixels: make([]byte, targetWidth*targetHeight),
	}
	for y := 0; y < source.Height; y++ {
		sourceRow := y * source.Stride
		for x := 0; x < source.Width; x++ {
			destX, destY, _, _ := mapSourcePixel(x, y, source.Width, source.Height, rotation, mirror)
			destination.Pixels[destY*destination.Stride+destX] = source.Pixels[sourceRow+x]
		}
	}
	return destination
}

// reorderChromaPlane maps a chroma plane with the same mapping as luma onto the
// chroma grid derived from the target luma geometry. Any edge column not
// covered by a mapped sample is filled by replicating the nearest preceding
// sample, so the last chroma column is never left empty.
func reorderChromaPlane(source *Plane, targetLumaWidth, targetLumaHeight, rotation int, mirror bool) Plane {
	targetWidth, targetHeight := chromaTargetSize(targetLumaWidth, targetLumaHeight)
	destination := Plane{
		Width:  targetWidth,
		Height: targetHeight,
		Stride: targetWidth,
		Pixels: make([]byte, targetWidth*targetHeight),
	}
	written := make([]bool, targetWidth*targetHeight)
	for y := 0; y < source.Height; y++ {
		sourceRow := y * source.Stride
		for x := 0; x < source.Width; x++ {
			destX, destY, _, _ := mapSourcePixel(x, y, source.Width, source.Height, rotation, mirror)
			if destX < 0 || destX >= targetWidth || destY < 0 || destY >= targetHeight {
				continue
			}
			index := destY*destination.Stride + destX
			destination.Pixels[index] = source.Pixels[sourceRow+x]
			written[index] = true
		}
	}
	for y := 0; y < targetHeight; y++ {
		rowStart := y * targetWidth
		rightmost := -1
		for x := targetWidth - 1; x >= 0; x-- {
			if written[rowStart+x] {
				rightmost = x
				break
			}
		}
		if rightmost < 0 {
			continue
		}
		value := destination.Pixels[rowStart+rightmost]
		for x := rightmost + 1; x < targetWidth; x++ {
			destination.Pixels[rowStart+x] = value
			written[rowStart+x] = true
		}
	}
	return destination
}

func cloneFrame(frame *Frame) *Frame {
	clone := *frame
	for i := range frame.Planes {
		clone.Planes[i] = frame.Planes[i]
		clone.Planes[i].Pixels = append([]byte(nil), frame.Planes[i].Pixels...)
	}
	return &clone
}

// allocateTargetFrame builds the not-yet-filled destination frame with final
// geometry and strides derived from the target dimensions.
func allocateTargetFrame(source *Frame) *Frame {
	targetWidth, targetHeight, _ := targetSize(source.Width, source.Height, source.Rotation)
	destination := &Frame{Width: targetWidth, Height: targetHeight}
	destination.Planes[0] = Plane{
		Width:  targetWidth,
		Height: targetHeight,
		Stride: targetWidth,
		Pixels: make([]byte, targetWidth*targetHeight),
	}
	for i := 1; i < 3; i++ {
		chromaWidth, chromaHeight := chromaTargetSize(targetWidth, targetHeight)
		destination.Planes[i] = Plane{
			Width:  chromaWidth,
			Height: chromaHeight,
			Stride: chromaWidth,
			Pixels: make([]byte, chromaWidth*chromaHeight),
		}
	}
	return destination
}

// buildTargetFrame produces a complete reordered frame from a validated source.
// The returned frame carries zeroed orientation metadata; the source is never
// modified.
func buildTargetFrame(source *Frame) *Frame {
	destination := allocateTargetFrame(source)
	destination.Planes[0] = reorderPlane(&source.Planes[0], source.Rotation, source.Mirror)
	for i := 1; i < 3; i++ {
		destination.Planes[i] = reorderChromaPlane(&source.Planes[i], destination.Width, destination.Height, source.Rotation, source.Mirror)
	}
	destination.Rotation = 0
	destination.Mirror = false
	return destination
}

// writeLumaRow moves one source luma row into the streamed target. A source row
// maps to a target row for 0/180 and to a target column for 90/270; the shared
// mapper handles both.
func (job *orientationJob) writeLumaRow(sourceRow int) {
	source := &job.src.Planes[0]
	destination := &job.dst.Planes[0]
	rowOffset := sourceRow * source.Stride
	for x := 0; x < job.src.Width; x++ {
		destX, destY, _, _ := mapSourcePixel(x, sourceRow, job.src.Width, job.src.Height, job.src.Rotation, job.src.Mirror)
		destination.Pixels[destY*destination.Stride+destX] = source.Pixels[rowOffset+x]
	}
}

func (a *FrameOrientationApplier) budgetExceeded(width, height int) bool {
	return a.cfg.MaxPixels > 0 && width*height > a.cfg.MaxPixels
}

// Apply reorders the frame into a new frame and clears the orientation metadata
// on the result. The source frame and its metadata are left untouched.
func (a *FrameOrientationApplier) Apply(frame *Frame) (*Frame, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	if err := validateFrame(frame); err != nil {
		return nil, err
	}
	targetWidth, targetHeight, err := targetSize(frame.Width, frame.Height, frame.Rotation)
	if err != nil {
		return nil, err
	}
	if a.budgetExceeded(targetWidth, targetHeight) {
		a.stats.Rejected++
		return nil, ErrFrameBudget
	}

	output := buildTargetFrame(frame)
	a.stats.Applied++
	a.stats.Cleared++
	return output, nil
}

// Begin starts a row-by-row reordering run for the frame.
func (a *FrameOrientationApplier) Begin(frame *Frame) error {
	a.mu.Lock()
	defer a.mu.Unlock()

	if a.job != nil {
		return ErrJobInUse
	}
	if err := validateFrame(frame); err != nil {
		return err
	}
	targetWidth, targetHeight, err := targetSize(frame.Width, frame.Height, frame.Rotation)
	if err != nil {
		return err
	}
	if a.budgetExceeded(targetWidth, targetHeight) {
		a.stats.Rejected++
		return ErrFrameBudget
	}

	source := cloneFrame(frame)
	a.job = &orientationJob{
		src:   source,
		dst:   allocateTargetFrame(source),
		done:  0,
		total: source.Height,
	}
	return nil
}

// Step moves up to rows source rows into the target of the active run and
// reports how many rows were moved. A non-positive row count processes all
// remaining rows.
func (a *FrameOrientationApplier) Step(rows int) (int, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	job := a.job
	if job == nil {
		return 0, ErrNoActiveJob
	}
	remaining := job.total - job.done
	moved := rows
	if moved <= 0 {
		moved = remaining
	}
	if moved > remaining {
		moved = remaining
	}
	for offset := 0; offset < moved; offset++ {
		job.writeLumaRow(job.done + offset)
	}
	job.done += moved
	a.stats.RowsWritten += moved
	return moved, nil
}

// Progress reports the completed and total source rows of the active run.
func (a *FrameOrientationApplier) Progress() (done, total int, active bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job == nil {
		return 0, 0, false
	}
	return a.job.done, a.job.total, true
}

// Finish completes the active run and returns the cleared target frame.
func (a *FrameOrientationApplier) Finish() (*Frame, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	job := a.job
	if job == nil {
		return nil, ErrNoActiveJob
	}
	if job.done < job.total {
		return nil, ErrJobIncomplete
	}

	for planeIndex := 1; planeIndex < len(job.dst.Planes); planeIndex++ {
		job.dst.Planes[planeIndex] = reorderChromaPlane(
			&job.src.Planes[planeIndex],
			job.dst.Width,
			job.dst.Height,
			job.src.Rotation,
			job.src.Mirror,
		)
	}
	job.dst.Rotation = 0
	job.dst.Mirror = false

	output := job.dst
	resumed := job.resumed
	a.job = nil
	a.stats.Applied++
	a.stats.Cleared++
	if resumed {
		a.stats.Resumed++
	}
	return output, nil
}

// Abort discards the active run.
func (a *FrameOrientationApplier) Abort() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.job == nil {
		return ErrNoActiveJob
	}
	a.job = nil
	return nil
}

// Stats reports how many frames were reordered, rejected, resumed or cleared
// and how many source rows were written.
func (a *FrameOrientationApplier) Stats() OrientationStats {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.stats
}

// Reset drops the active run and the statistics while keeping the configuration.
func (a *FrameOrientationApplier) Reset() error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.job = nil
	a.stats = OrientationStats{}
	return nil
}

// --- Snapshot / restore -----------------------------------------------------

type snapshotEnvelope struct {
	Magic   string            `json:"magic"`
	Version int               `json:"version"`
	Config  OrientationConfig `json:"config"`
	Stats   OrientationStats  `json:"stats"`
	Job     *jobSnapshot      `json:"job,omitempty"`
}

type jobSnapshot struct {
	Done   int           `json:"done"`
	Total  int           `json:"total"`
	Source frameSnapshot `json:"source"`
	Target frameSnapshot `json:"target"`
}

type frameSnapshot struct {
	Width    int             `json:"width"`
	Height   int             `json:"height"`
	Rotation int             `json:"rotation"`
	Mirror   bool            `json:"mirror"`
	Planes   []planeSnapshot `json:"planes"`
}

type planeSnapshot struct {
	Width  int    `json:"width"`
	Height int    `json:"height"`
	Stride int    `json:"stride"`
	Pixels []byte `json:"pixels"`
}

func planeToSnapshot(plane *Plane) planeSnapshot {
	return planeSnapshot{
		Width:  plane.Width,
		Height: plane.Height,
		Stride: plane.Stride,
		Pixels: append([]byte(nil), plane.Pixels...),
	}
}

func frameToSnapshot(frame *Frame) frameSnapshot {
	snapshot := frameSnapshot{
		Width:    frame.Width,
		Height:   frame.Height,
		Rotation: frame.Rotation,
		Mirror:   frame.Mirror,
		Planes:   make([]planeSnapshot, len(frame.Planes)),
	}
	for i := range frame.Planes {
		snapshot.Planes[i] = planeToSnapshot(&frame.Planes[i])
	}
	return snapshot
}

func planeFromSnapshot(snapshot planeSnapshot) Plane {
	return Plane{
		Width:  snapshot.Width,
		Height: snapshot.Height,
		Stride: snapshot.Stride,
		Pixels: append([]byte(nil), snapshot.Pixels...),
	}
}

func frameFromSnapshot(snapshot *frameSnapshot) (*Frame, error) {
	if snapshot == nil || len(snapshot.Planes) != 3 {
		return nil, ErrBadSnapshot
	}
	frame := &Frame{
		Width:    snapshot.Width,
		Height:   snapshot.Height,
		Rotation: snapshot.Rotation,
		Mirror:   snapshot.Mirror,
	}
	for i, plane := range snapshot.Planes {
		frame.Planes[i] = planeFromSnapshot(plane)
	}
	return frame, nil
}

func jobToSnapshot(job *orientationJob) *jobSnapshot {
	return &jobSnapshot{
		Done:   job.done,
		Total:  job.total,
		Source: frameToSnapshot(job.src),
		Target: frameToSnapshot(job.dst),
	}
}

// Snapshot exports the configuration, statistics and any active run, including
// completed row number, source/target strides and orientation flags.
func (a *FrameOrientationApplier) Snapshot() ([]byte, error) {
	a.mu.Lock()
	defer a.mu.Unlock()

	envelope := snapshotEnvelope{
		Magic:   snapshotMagic,
		Version: snapshotVersion,
		Config:  a.cfg,
		Stats:   a.stats,
	}
	if a.job != nil {
		envelope.Job = jobToSnapshot(a.job)
	}
	data, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func jobFromSnapshot(snapshot *jobSnapshot) (*orientationJob, error) {
	if snapshot == nil {
		return nil, ErrBadSnapshot
	}
	source, err := frameFromSnapshot(&snapshot.Source)
	if err != nil {
		return nil, err
	}
	target, err := frameFromSnapshot(&snapshot.Target)
	if err != nil {
		return nil, err
	}
	if snapshot.Total != source.Height || snapshot.Done < 0 || snapshot.Done > snapshot.Total {
		return nil, ErrBadSnapshot
	}
	if err := validateFrame(source); err != nil {
		return nil, ErrBadSnapshot
	}
	targetWidth, targetHeight, err := targetSize(source.Width, source.Height, source.Rotation)
	if err != nil {
		return nil, ErrBadSnapshot
	}
	if target.Width != targetWidth || target.Height != targetHeight {
		return nil, ErrBadSnapshot
	}
	luma := &target.Planes[0]
	if luma.Width != targetWidth || luma.Height != targetHeight || luma.Stride != targetWidth {
		return nil, ErrBadSnapshot
	}
	for i := range target.Planes {
		plane := &target.Planes[i]
		if plane.Width <= 0 || plane.Height <= 0 || plane.Stride < plane.Width {
			return nil, ErrBadSnapshot
		}
		required := plane.Stride * plane.Height
		if required < 0 || len(plane.Pixels) < required {
			return nil, ErrBadSnapshot
		}
	}
	return &orientationJob{
		src:     source,
		dst:     target,
		done:    snapshot.Done,
		total:   snapshot.Total,
		resumed: true,
	}, nil
}

// Restore replaces the applier state from a snapshot produced by Snapshot.
// Empty or unrecognized payloads return ErrBadSnapshot and leave the current
// job and statistics untouched.
func (a *FrameOrientationApplier) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion {
		return ErrBadSnapshot
	}
	if envelope.Config.MaxPixels < 0 {
		return ErrBadSnapshot
	}
	if envelope.Stats.Applied < 0 || envelope.Stats.Rejected < 0 || envelope.Stats.Resumed < 0 ||
		envelope.Stats.Cleared < 0 || envelope.Stats.RowsWritten < 0 {
		return ErrBadSnapshot
	}

	var restoredJob *orientationJob
	if envelope.Job != nil {
		job, err := jobFromSnapshot(envelope.Job)
		if err != nil {
			return ErrBadSnapshot
		}
		restoredJob = job
	}

	a.mu.Lock()
	defer a.mu.Unlock()
	a.cfg = envelope.Config
	a.stats = envelope.Stats
	a.job = restoredJob
	return nil
}
