package task

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"unicode"
)

// Errors reported while loading lines, stepping characters and moving state
// through snapshots.
var (
	ErrInvalidRequest = errors.New("invalid request")
	ErrNoLine         = errors.New("no line loaded")
	ErrLineIncomplete = errors.New("line not fully stepped")
	ErrLineTooLong    = errors.New("line exceeds the rune bound")
	ErrBadSnapshot    = errors.New("malformed bidi snapshot")
)

// Direction is the resolved base or run direction.
type Direction int

// Directions used for the base direction and resolved runs.
const (
	DirLTR Direction = iota
	DirRTL
)

// CharClass is the bidi class of one rune.
type CharClass int

// Character classes produced by ClassifyRune.
const (
	ClassLTR CharClass = iota
	ClassRTL
	ClassNeutral
	ClassDigit
	ClassControl
)

// DirectionRun is one resolved run in visual order. Start and End are rune
// offsets into the visual string and End is exclusive.
type DirectionRun struct {
	Start     int
	End       int
	Direction Direction
	Depth     int
}

// StepReport describes the character consumed by one Step call.
type StepReport struct {
	Index  int
	Class  CharClass
	Depth  int
	Pushed bool
	Popped bool
	Done   bool
}

// ReorderResult is the visual order of one finished line.
type ReorderResult struct {
	Base     Direction
	Visual   string
	Runs     []DirectionRun
	Mirrored int
	MaxDepth int
	Runes    int
}

// BidiConfig carries the nesting and line length bounds.
type BidiConfig struct {
	MaxDepth        int
	MaxRunesPerLine int
}

// BidiStats reports finished lines and reordering work.
type BidiStats struct {
	Lines         int
	Runes         int
	ReorderedRuns int
	Mirrored      int
	Rejected      int
}

type bidiItemKind int

const (
	bidiItemChar bidiItemKind = iota
	bidiItemChild
)

// bidiItem is one direct character or one nested layer block. Items retain
// logical order inside their owning layer.
type bidiItem struct {
	Kind        bidiItemKind `json:"k"`
	Char        rune         `json:"c,omitempty"`
	Source      int          `json:"s,omitempty"`
	Class       CharClass    `json:"cl,omitempty"`
	Neutralized bool         `json:"n,omitempty"`
	Child       *bidiLayer   `json:"child,omitempty"`
}

// bidiLayer is one embedding/override level. The root layer has depth zero.
type bidiLayer struct {
	Dir      Direction  `json:"d"`
	Override bool       `json:"o,omitempty"`
	Depth    int        `json:"z"`
	Items    []bidiItem `json:"i,omitempty"`
}

// SubtitleBidiReorderer owns the current line, the direction stack and the
// previous line base direction.
type SubtitleBidiReorderer struct {
	cfg BidiConfig
	mu  sync.Mutex

	prevBase Direction

	line       []rune
	classes    []CharClass
	cursor     int
	hasLine    bool
	finished   bool
	lineBase   Direction
	root       *bidiLayer
	stack      []*bidiLayer
	maxDepth   int
	lastRuns   []DirectionRun
	lastResult ReorderResult
	stats      BidiStats
}

// NewSubtitleBidiReorderer builds an empty reorderer with the given limits.
func NewSubtitleBidiReorderer(cfg BidiConfig) *SubtitleBidiReorderer {
	return &SubtitleBidiReorderer{cfg: cfg}
}

// Config returns the limits the reorderer was built with.
func (r *SubtitleBidiReorderer) Config() BidiConfig {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.cfg
}

// ClassifyRune returns the bidi class of one rune.
func (r *SubtitleBidiReorderer) ClassifyRune(ch rune) CharClass {
	return classify(ch)
}

func classify(ch rune) CharClass {
	if isDirectionControl(ch) {
		return ClassControl
	}
	if unicode.IsDigit(ch) {
		return ClassDigit
	}
	if unicode.IsLetter(ch) {
		if isRTLScriptLetter(ch) {
			return ClassRTL
		}
		return ClassLTR
	}
	return ClassNeutral
}

func isDirectionControl(ch rune) bool {
	switch ch {
	case '\u061C', '\u200E', '\u200F',
		'\u202A', '\u202B', '\u202C', '\u202D', '\u202E',
		'\u2066', '\u2067', '\u2068', '\u2069',
		'\u206A', '\u206B', '\u206C', '\u206D', '\u206E', '\u206F':
		return true
	}
	return false
}

func isRTLScriptLetter(ch rune) bool {
	switch {
	case ch >= 0x0590 && ch <= 0x05FF: // Hebrew
		return true
	case ch >= 0x0600 && ch <= 0x06FF: // Arabic
		return true
	case ch >= 0x0700 && ch <= 0x074F: // Syriac
		return true
	case ch >= 0x0750 && ch <= 0x077F: // Arabic Supplement
		return true
	case ch >= 0x0780 && ch <= 0x07BF: // Thaana
		return true
	case ch >= 0x07C0 && ch <= 0x07FF: // NKo
		return true
	case ch >= 0x0800 && ch <= 0x08FF: // Samaritan, Mandaic, Arabic Extended-A
		return true
	case ch >= 0xFB1D && ch <= 0xFDFF: // Hebrew/Arabic presentation forms
		return true
	case ch >= 0xFE70 && ch <= 0xFEFF: // Arabic presentation forms-B
		return true
	case ch >= 0x10800 && ch <= 0x10FFF: // Cypriot, Kharoshthi, etc.
		return true
	case ch >= 0x1E800 && ch <= 0x1EFFF: // Mende Kikakui, Adlam, etc.
		return true
	}
	return false
}

// MirrorRune returns the mirrored form of a paired bracket.
func (r *SubtitleBidiReorderer) MirrorRune(ch rune) (rune, bool) {
	return mirrorRune(ch)
}

func mirrorRune(ch rune) (rune, bool) {
	switch ch {
	case '(':
		return ')', true
	case ')':
		return '(', true
	case '[':
		return ']', true
	case ']':
		return '[', true
	case '{':
		return '}', true
	case '}':
		return '{', true
	case '<':
		return '>', true
	case '>':
		return '<', true
	case '（':
		return '）', true
	case '）':
		return '（', true
	case '［':
		return '］', true
	case '］':
		return '［', true
	case '｛':
		return '｝', true
	case '｝':
		return '｛', true
	case '〈':
		return '〉', true
	case '〉':
		return '〈', true
	case '《':
		return '》', true
	case '》':
		return '《', true
	case '「':
		return '」', true
	case '」':
		return '「', true
	case '『':
		return '』', true
	case '』':
		return '『', true
	case '【':
		return '】', true
	case '】':
		return '【', true
	case '〔':
		return '〕', true
	case '〕':
		return '〔', true
	case '〖':
		return '〗', true
	case '〗':
		return '〖', true
	case '〘':
		return '〙', true
	case '〙':
		return '〘', true
	case '〚':
		return '〛', true
	case '〛':
		return '〚', true
	}
	return 0, false
}

type controlAction int

const (
	controlNone controlAction = iota
	controlPush
	controlPop
)

func actionForControl(ch rune) (controlAction, Direction, bool) {
	switch ch {
	case '\u202A': // LRE
		return controlPush, DirLTR, false
	case '\u202B': // RLE
		return controlPush, DirRTL, false
	case '\u202C': // PDF
		return controlPop, 0, false
	case '\u202D': // LRO
		return controlPush, DirLTR, true
	case '\u202E': // RLO
		return controlPush, DirRTL, true
	}
	return controlNone, 0, false
}

// LoadLine starts a new line and resets the character cursor and the stack.
func (r *SubtitleBidiReorderer) LoadLine(line string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.loadLine(line)
}

func (r *SubtitleBidiReorderer) loadLine(line string) error {
	runes := []rune(line)
	if len(runes) > r.cfg.MaxRunesPerLine {
		r.stats.Rejected++
		return ErrLineTooLong
	}

	base := r.prevBase
	for _, ch := range runes {
		class := classify(ch)
		if class == ClassLTR {
			base = DirLTR
			break
		}
		if class == ClassRTL {
			base = DirRTL
			break
		}
	}

	classes := make([]CharClass, len(runes))
	for i, ch := range runes {
		classes[i] = classify(ch)
	}

	root := &bidiLayer{Dir: base, Depth: 0}
	r.line = runes
	r.classes = classes
	r.cursor = 0
	r.hasLine = true
	r.finished = false
	r.lineBase = base
	r.root = root
	r.stack = []*bidiLayer{root}
	r.maxDepth = 0
	return nil
}

// Step consumes the rune at the cursor and advances it.
func (r *SubtitleBidiReorderer) Step() (StepReport, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.step()
}

func (r *SubtitleBidiReorderer) step() (StepReport, error) {
	if !r.hasLine {
		return StepReport{}, ErrNoLine
	}
	if r.cursor >= len(r.line) {
		return StepReport{Index: r.cursor, Done: true}, nil
	}

	index := r.cursor
	ch := r.line[index]
	class := r.classes[index]
	r.cursor++
	r.stats.Runes++

	report := StepReport{Index: index, Class: class}
	currentDepth := len(r.stack) - 1

	if class == ClassControl {
		action, dir, override := actionForControl(ch)
		switch action {
		case controlPush:
			if currentDepth >= r.cfg.MaxDepth {
				r.appendChar(ch, class, index, true)
				report.Depth = currentDepth
			} else {
				child := &bidiLayer{Dir: dir, Override: override, Depth: currentDepth + 1}
				parent := r.stack[len(r.stack)-1]
				parent.Items = append(parent.Items, bidiItem{
					Kind:   bidiItemChild,
					Source: index,
					Child:  child,
				})
				r.stack = append(r.stack, child)
				if child.Depth > r.maxDepth {
					r.maxDepth = child.Depth
				}
				report.Depth = child.Depth
				report.Pushed = true
			}
		case controlPop:
			if len(r.stack) > 1 {
				r.stack = r.stack[:len(r.stack)-1]
				report.Depth = len(r.stack) - 1
				report.Popped = true
			} else {
				report.Depth = currentDepth
			}
		default:
			r.appendChar(ch, class, index, true)
			report.Depth = currentDepth
		}
	} else {
		r.appendChar(ch, class, index, false)
		report.Depth = currentDepth
	}

	if r.cursor >= len(r.line) {
		report.Done = true
	}
	return report, nil
}

func (r *SubtitleBidiReorderer) appendChar(ch rune, class CharClass, source int, neutralized bool) {
	layer := r.stack[len(r.stack)-1]
	layer.Items = append(layer.Items, bidiItem{
		Kind:        bidiItemChar,
		Char:        ch,
		Source:      source,
		Class:       class,
		Neutralized: neutralized,
	})
}

// Finish resolves runs, mirrors brackets and returns the visual order.
func (r *SubtitleBidiReorderer) Finish() (ReorderResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.finish()
}

func (r *SubtitleBidiReorderer) finish() (ReorderResult, error) {
	if !r.hasLine {
		return ReorderResult{}, ErrNoLine
	}
	if r.cursor < len(r.line) {
		return ReorderResult{}, ErrLineIncomplete
	}
	if r.finished {
		return cloneResult(r.lastResult), nil
	}

	var out []rune
	var runs []DirectionRun
	mirrored := 0
	resolveLayer(r.root, &out, &runs, &mirrored)

	result := ReorderResult{
		Base:     r.lineBase,
		Visual:   string(out),
		Runs:     append([]DirectionRun(nil), runs...),
		Mirrored: mirrored,
		MaxDepth: r.maxDepth,
		Runes:    len(r.line),
	}

	r.lastRuns = append([]DirectionRun(nil), runs...)
	r.lastResult = cloneResult(result)
	r.finished = true
	r.prevBase = r.lineBase
	r.stats.Lines++
	r.stats.ReorderedRuns += len(runs)
	r.stats.Mirrored += mirrored
	return result, nil
}

func cloneResult(result ReorderResult) ReorderResult {
	result.Runs = append([]DirectionRun(nil), result.Runs...)
	return result
}

type layerPiece struct {
	text  []rune
	dir   Direction
	child *bidiLayer
}

func resolveLayer(layer *bidiLayer, out *[]rune, runs *[]DirectionRun, mirrored *int) {
	if layer == nil {
		return
	}

	dirs := make([]Direction, len(layer.Items))
	lastStrong := layer.Dir
	hasStrong := false

	for i := 0; i < len(layer.Items); i++ {
		item := &layer.Items[i]
		if item.Kind == bidiItemChild {
			if item.Child != nil {
				dirs[i] = item.Child.Dir
			}
			continue
		}

		class := item.Class
		if item.Neutralized {
			class = ClassNeutral
		}
		if layer.Override {
			dirs[i] = layer.Dir
			continue
		}

		switch class {
		case ClassDigit:
			end := digitGroupEnd(layer.Items, i)
			for j := i; j < end; j++ {
				dirs[j] = DirLTR
			}
			i = end - 1
		case ClassLTR:
			dirs[i] = DirLTR
			lastStrong = DirLTR
			hasStrong = true
		case ClassRTL:
			dirs[i] = DirRTL
			lastStrong = DirRTL
			hasStrong = true
		default:
			if hasStrong {
				dirs[i] = lastStrong
			} else {
				dirs[i] = layer.Dir
			}
		}
	}

	pieces := make([]layerPiece, 0, len(layer.Items))
	var segment []rune
	var segmentDir Direction
	segmentOpen := false

	flush := func() {
		if segmentOpen {
			pieces = append(pieces, layerPiece{text: segment, dir: segmentDir})
			segment = nil
			segmentOpen = false
		}
	}

	for i := range layer.Items {
		item := &layer.Items[i]
		if item.Kind == bidiItemChild {
			flush()
			if item.Child != nil {
				pieces = append(pieces, layerPiece{child: item.Child})
			}
			continue
		}
		dir := dirs[i]
		if !segmentOpen || dir != segmentDir {
			flush()
			segment = []rune{item.Char}
			segmentDir = dir
			segmentOpen = true
		} else {
			segment = append(segment, item.Char)
		}
	}
	flush()

	if layer.Dir == DirRTL {
		for left, right := 0, len(pieces)-1; left < right; left, right = left+1, right-1 {
			pieces[left], pieces[right] = pieces[right], pieces[left]
		}
	}

	for _, piece := range pieces {
		if piece.child != nil {
			resolveLayer(piece.child, out, runs, mirrored)
			continue
		}
		start := len(*out)
		if piece.dir == DirRTL {
			for i := len(piece.text) - 1; i >= 0; i-- {
				ch := piece.text[i]
				if mirroredCh, ok := mirrorRune(ch); ok {
					ch = mirroredCh
					*mirrored++
				}
				*out = append(*out, ch)
			}
		} else {
			*out = append(*out, piece.text...)
		}
		*runs = append(*runs, DirectionRun{
			Start:     start,
			End:       len(*out),
			Direction: piece.dir,
			Depth:     layer.Depth,
		})
	}
}

func digitGroupEnd(items []bidiItem, start int) int {
	end := start
	digits := 0
	trailingSymbol := false

	for end < len(items) {
		item := &items[end]
		if item.Kind != bidiItemChar {
			break
		}
		class := item.Class
		if item.Neutralized {
			class = ClassNeutral
		}
		if class == ClassDigit {
			digits++
			end++
			continue
		}
		if class != ClassNeutral || !isDigitSeparator(item.Char) {
			break
		}
		if end+1 < len(items) && items[end+1].Kind == bidiItemChar {
			nextClass := items[end+1].Class
			if items[end+1].Neutralized {
				nextClass = ClassNeutral
			}
			if nextClass == ClassDigit {
				end++
				continue
			}
		}
		if digits == 1 && !trailingSymbol {
			trailingSymbol = true
			end++
			break
		}
		break
	}
	if end <= start {
		return start + 1
	}
	return end
}

func isDigitSeparator(ch rune) bool {
	switch ch {
	case '.', ',', '\u066B', '\u066C':
		return true
	}
	return false
}

// ReorderLine loads, steps and finishes one line in a single call.
func (r *SubtitleBidiReorderer) ReorderLine(line string) (ReorderResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	if err := r.loadLine(line); err != nil {
		return ReorderResult{}, err
	}
	for {
		report, err := r.step()
		if err != nil {
			return ReorderResult{}, err
		}
		if report.Done {
			break
		}
	}
	return r.finish()
}

// Runs returns the runs of the last finished line.
func (r *SubtitleBidiReorderer) Runs() []DirectionRun {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]DirectionRun(nil), r.lastRuns...)
}

// Stats reports finished lines, runs and mirrored brackets.
func (r *SubtitleBidiReorderer) Stats() BidiStats {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.stats
}

const snapshotPrefix = "SBR1:"

type bidiStackEntry struct {
	Dir      Direction `json:"d"`
	Override bool      `json:"o,omitempty"`
	Depth    int       `json:"z"`
}

type bidiSnapshot struct {
	Version  int              `json:"v"`
	PrevBase Direction        `json:"pb"`
	Line     []rune           `json:"l,omitempty"`
	Classes  []CharClass      `json:"cl,omitempty"`
	Cursor   int              `json:"c"`
	HasLine  bool             `json:"h"`
	Finished bool             `json:"f"`
	LineBase Direction        `json:"lb"`
	Root     *bidiLayer       `json:"r,omitempty"`
	Stack    []bidiStackEntry `json:"st,omitempty"`
	MaxDepth int              `json:"md"`
	Stats    BidiStats        `json:"s"`
	Runs     []DirectionRun   `json:"ru,omitempty"`
	Last     ReorderResult    `json:"lr"`
}

// Snapshot exports the previous base direction, cursor, stack and stats.
func (r *SubtitleBidiReorderer) Snapshot() ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	stack := make([]bidiStackEntry, 0, len(r.stack))
	for _, layer := range r.stack {
		if layer == nil {
			continue
		}
		stack = append(stack, bidiStackEntry{
			Dir:      layer.Dir,
			Override: layer.Override,
			Depth:    layer.Depth,
		})
	}

	snap := bidiSnapshot{
		Version:  1,
		PrevBase: r.prevBase,
		Line:     append([]rune(nil), r.line...),
		Classes:  append([]CharClass(nil), r.classes...),
		Cursor:   r.cursor,
		HasLine:  r.hasLine,
		Finished: r.finished,
		LineBase: r.lineBase,
		Root:     r.root,
		Stack:    stack,
		MaxDepth: r.maxDepth,
		Stats:    r.stats,
		Runs:     append([]DirectionRun(nil), r.lastRuns...),
		Last:     cloneResult(r.lastResult),
	}

	payload, err := json.Marshal(snap)
	if err != nil {
		return nil, err
	}
	return append([]byte(snapshotPrefix), payload...), nil
}

// Restore replaces the whole reorderer state from a snapshot.
func (r *SubtitleBidiReorderer) Restore(data []byte) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	if len(data) == 0 || !bytes.HasPrefix(data, []byte(snapshotPrefix)) {
		return ErrBadSnapshot
	}

	var snap bidiSnapshot
	decoder := json.NewDecoder(bytes.NewReader(data[len(snapshotPrefix):]))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&snap); err != nil {
		return ErrBadSnapshot
	}
	if err := decoder.Decode(&struct{}{}); err != io.EOF {
		return ErrBadSnapshot
	}
	if snap.Version != 1 {
		return ErrBadSnapshot
	}
	if snap.PrevBase < DirLTR || snap.PrevBase > DirRTL {
		return ErrBadSnapshot
	}
	if snap.Cursor < 0 || snap.Cursor > len(snap.Line) {
		return ErrBadSnapshot
	}
	if len(snap.Classes) != len(snap.Line) {
		return ErrBadSnapshot
	}
	for _, class := range snap.Classes {
		if class < ClassLTR || class > ClassControl {
			return ErrBadSnapshot
		}
	}
	if snap.HasLine {
		if snap.Root == nil || snap.Root.Depth != 0 || snap.Root.Dir != snap.LineBase || snap.Root.Override ||
			snap.LineBase < DirLTR || snap.LineBase > DirRTL {
			return ErrBadSnapshot
		}
		if len(snap.Stack) == 0 {
			return ErrBadSnapshot
		}
	} else if snap.Root != nil || len(snap.Stack) != 0 || len(snap.Line) != 0 || snap.Cursor != 0 {
		return ErrBadSnapshot
	}
	if snap.Finished && (!snap.HasLine || snap.Cursor != len(snap.Line)) {
		return ErrBadSnapshot
	}
	if snap.MaxDepth < 0 || snap.Stats.Lines < 0 || snap.Stats.Runes < 0 || snap.Stats.ReorderedRuns < 0 ||
		snap.Stats.Mirrored < 0 || snap.Stats.Rejected < 0 || !validateLayer(snap.Root, 0) {
		return ErrBadSnapshot
	}

	stack, ok := rebuildStack(snap.Root, snap.Stack)
	if !ok {
		return ErrBadSnapshot
	}

	r.prevBase = snap.PrevBase
	r.line = append([]rune(nil), snap.Line...)
	r.classes = append([]CharClass(nil), snap.Classes...)
	r.cursor = snap.Cursor
	r.hasLine = snap.HasLine
	r.finished = snap.Finished
	r.lineBase = snap.LineBase
	r.root = snap.Root
	r.stack = stack
	r.maxDepth = snap.MaxDepth
	r.lastRuns = append([]DirectionRun(nil), snap.Runs...)
	r.lastResult = cloneResult(snap.Last)
	r.stats = snap.Stats
	return nil
}

func rebuildStack(root *bidiLayer, entries []bidiStackEntry) ([]*bidiLayer, bool) {
	if root == nil {
		if len(entries) != 0 {
			return nil, false
		}
		return nil, true
	}
	if len(entries) == 0 {
		return nil, false
	}

	stack := make([]*bidiLayer, 0, len(entries))
	current := root
	for depth := 0; depth < len(entries); depth++ {
		entry := entries[depth]
		if current == nil || entry.Depth != depth || current.Depth != depth {
			return nil, false
		}
		if entry.Dir < DirLTR || entry.Dir > DirRTL || entry.Override != current.Override ||
			entry.Dir != current.Dir {
			return nil, false
		}
		stack = append(stack, current)
		if depth+1 == len(entries) {
			break
		}
		if len(current.Items) == 0 {
			return nil, false
		}
		last := &current.Items[len(current.Items)-1]
		if last.Kind != bidiItemChild || last.Child == nil {
			return nil, false
		}
		current = last.Child
	}
	return stack, true
}

func validateLayer(layer *bidiLayer, depth int) bool {
	if layer == nil {
		return depth == 0
	}
	if layer.Depth != depth {
		return false
	}
	if layer.Dir < DirLTR || layer.Dir > DirRTL {
		return false
	}
	for i := range layer.Items {
		item := &layer.Items[i]
		switch item.Kind {
		case bidiItemChar:
			if item.Class < ClassLTR || item.Class > ClassControl {
				return false
			}
		case bidiItemChild:
			if !validateLayer(item.Child, depth+1) {
				return false
			}
		default:
			return false
		}
	}
	return true
}
