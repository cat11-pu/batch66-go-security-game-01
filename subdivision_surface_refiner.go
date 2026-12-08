package task

import (
	"encoding/json"
	"errors"
	"sort"
	"strings"
	"sync"
)

// Errors reported while registering meshes, marking creases and committing a
// subdivision level.
var (
	ErrInvalidMesh  = errors.New("invalid mesh")
	ErrMeshExists   = errors.New("mesh already registered")
	ErrMeshNotFound = errors.New("mesh not found")
	ErrEdgeNotFound = errors.New("edge not found")
	ErrDepthLimit   = errors.New("depth limit reached")
	ErrFaceBudget   = errors.New("face budget exceeded")
	ErrBadSnapshot  = errors.New("malformed refiner snapshot")
)

// Vec3 is one point in mesh space.
type Vec3 struct {
	X float64
	Y float64
	Z float64
}

// Face lists the vertex indices of one polygon in winding order.
type Face struct {
	Verts []int
}

// EdgeKey identifies an undirected edge by ascending vertex indices.
type EdgeKey struct {
	A int
	B int
}

// MeshDescriptor is one polygon mesh submitted for refinement.
type MeshDescriptor struct {
	ID       string
	Vertices []Vec3
	Faces    []Face
}

// RefinerConfig bounds subdivision depth and the faces committed per level.
// A non-positive FaceBudget means the face budget is not enforced.
type RefinerConfig struct {
	MaxDepth   int
	FaceBudget int
}

// SubdivisionResult reports one mesh after a committed level.
type SubdivisionResult struct {
	MeshID   string
	Level    int
	Vertices int
	Faces    int
}

// RefinerStats summarises registered meshes and committed work.
type RefinerStats struct {
	Meshes   int
	Creases  int
	Advances int
	Vertices int
	Faces    int
}

const (
	snapshotMagic   = "gsb/batch66-go-game-render-01/subdivision_surface_refiner"
	snapshotVersion = 1
)

type meshRuntime struct {
	id            string
	revision      int
	depth         int
	cursor        int
	baseVertices  []Vec3
	baseFaces     []Face
	creaseMarks   map[EdgeKey]struct{}
	vertices      []Vec3
	faces         []Face
	activeCreases map[EdgeKey]struct{}
}

type subdivisionOutput struct {
	vertices []Vec3
	faces    []Face
	creases  map[EdgeKey]struct{}
}

type edgeInfo struct {
	key      EdgeKey
	adjacent map[int]struct{}
	point    Vec3
}

type snapshotEnvelope struct {
	Magic    string         `json:"magic"`
	Version  int            `json:"version"`
	Config   RefinerConfig  `json:"config"`
	Advances int            `json:"advances"`
	Meshes   []snapshotMesh `json:"meshes"`
}

type snapshotMesh struct {
	ID            string    `json:"id"`
	Revision      int       `json:"revision"`
	Depth         int       `json:"depth"`
	Cursor        int       `json:"cursor"`
	BaseVertices  []Vec3    `json:"base_vertices"`
	BaseFaces     []Face    `json:"base_faces"`
	Creases       []EdgeKey `json:"creases"`
	Vertices      []Vec3    `json:"vertices"`
	Faces         []Face    `json:"faces"`
	ActiveCreases []EdgeKey `json:"active_creases"`
}

// SubdivisionSurfaceRefiner owns registered meshes, crease marks and the
// committed subdivision level of every mesh.
type SubdivisionSurfaceRefiner struct {
	mu       sync.Mutex
	cfg      RefinerConfig
	meshes   map[string]*meshRuntime
	advances int
}

// NewSubdivisionSurfaceRefiner builds an empty refiner with the given limits.
func NewSubdivisionSurfaceRefiner(cfg RefinerConfig) *SubdivisionSurfaceRefiner {
	return &SubdivisionSurfaceRefiner{
		cfg:    cfg,
		meshes: make(map[string]*meshRuntime),
	}
}

// Config returns the limits the refiner was built with.
func (r *SubdivisionSurfaceRefiner) Config() RefinerConfig {
	return r.cfg
}

// RegisterMesh validates and stores one mesh, returning its revision number.
func (r *SubdivisionSurfaceRefiner) RegisterMesh(m MeshDescriptor) (int, error) {
	if err := validateMeshDescriptor(m); err != nil {
		return 0, err
	}

	r.mu.Lock()
	defer r.mu.Unlock()

	if _, exists := r.meshes[m.ID]; exists {
		return 0, ErrMeshExists
	}

	baseVertices := cloneVec3s(m.Vertices)
	baseFaces := cloneFaces(m.Faces)
	mesh := &meshRuntime{
		id:            m.ID,
		revision:      len(r.meshes) + 1,
		depth:         r.cfg.MaxDepth,
		baseVertices:  baseVertices,
		baseFaces:     baseFaces,
		creaseMarks:   make(map[EdgeKey]struct{}),
		vertices:      cloneVec3s(baseVertices),
		faces:         cloneFaces(baseFaces),
		activeCreases: make(map[EdgeKey]struct{}),
	}
	r.meshes[m.ID] = mesh
	return mesh.revision, nil
}

// SetCrease marks or unmarks one existing edge of a registered mesh.
func (r *SubdivisionSurfaceRefiner) SetCrease(meshID string, edge EdgeKey, crease bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return ErrMeshNotFound
	}

	key := normalizeEdgeKey(edge.A, edge.B)
	if !edgeExistsInFaces(mesh.baseFaces, key) {
		return ErrEdgeNotFound
	}

	if crease {
		mesh.creaseMarks[key] = struct{}{}
		if mesh.cursor == 0 {
			mesh.activeCreases[key] = struct{}{}
		}
	} else {
		delete(mesh.creaseMarks, key)
		if mesh.cursor == 0 {
			delete(mesh.activeCreases, key)
		}
	}
	return nil
}

// CreaseEdges lists the marked crease edges of a registered mesh in ascending
// edge order.
func (r *SubdivisionSurfaceRefiner) CreaseEdges(meshID string) ([]EdgeKey, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return nil, ErrMeshNotFound
	}
	return sortedEdgeKeys(mesh.creaseMarks), nil
}

// SetDepth sets how many levels may be committed for one mesh.
func (r *SubdivisionSurfaceRefiner) SetDepth(meshID string, depth int) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return ErrMeshNotFound
	}
	if depth < 1 || depth > r.cfg.MaxDepth {
		return ErrDepthLimit
	}
	mesh.depth = depth
	return nil
}

// Depth returns the requested depth of one mesh.
func (r *SubdivisionSurfaceRefiner) Depth(meshID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return 0, ErrMeshNotFound
	}
	return mesh.depth, nil
}

// Advance commits the next subdivision level of one mesh.
func (r *SubdivisionSurfaceRefiner) Advance(meshID string) (SubdivisionResult, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return SubdivisionResult{}, ErrMeshNotFound
	}
	if mesh.cursor >= mesh.depth {
		return SubdivisionResult{}, ErrDepthLimit
	}

	nextFaceCount := 0
	for _, face := range mesh.faces {
		nextFaceCount += len(face.Verts)
	}
	if r.cfg.FaceBudget > 0 && nextFaceCount > r.cfg.FaceBudget {
		return SubdivisionResult{}, ErrFaceBudget
	}

	next := refineOnce(mesh.vertices, mesh.faces, mesh.activeCreases)
	mesh.vertices = next.vertices
	mesh.faces = next.faces
	mesh.activeCreases = next.creases
	mesh.cursor++
	r.advances++

	return SubdivisionResult{
		MeshID:   mesh.id,
		Level:    mesh.cursor,
		Vertices: len(mesh.vertices),
		Faces:    len(mesh.faces),
	}, nil
}

// Cursor returns how many levels have been committed for one mesh.
func (r *SubdivisionSurfaceRefiner) Cursor(meshID string) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return 0, ErrMeshNotFound
	}
	return mesh.cursor, nil
}

// Vertices returns the current vertex positions of one mesh.
func (r *SubdivisionSurfaceRefiner) Vertices(meshID string) ([]Vec3, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return nil, ErrMeshNotFound
	}
	return cloneVec3s(mesh.vertices), nil
}

// Faces returns the current faces of one mesh.
func (r *SubdivisionSurfaceRefiner) Faces(meshID string) ([]Face, error) {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return nil, ErrMeshNotFound
	}
	return cloneFaces(mesh.faces), nil
}

// Reset drops the committed levels of one mesh and keeps its crease marks.
func (r *SubdivisionSurfaceRefiner) Reset(meshID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()

	mesh, ok := r.meshes[meshID]
	if !ok {
		return ErrMeshNotFound
	}

	mesh.vertices = cloneVec3s(mesh.baseVertices)
	mesh.faces = cloneFaces(mesh.baseFaces)
	mesh.activeCreases = cloneEdgeSet(mesh.creaseMarks)
	mesh.cursor = 0
	return nil
}

// Snapshot exports registered meshes, crease marks and committed levels.
func (r *SubdivisionSurfaceRefiner) Snapshot() ([]byte, error) {
	r.mu.Lock()
	envelope := snapshotEnvelope{
		Magic:    snapshotMagic,
		Version:  snapshotVersion,
		Config:   r.cfg,
		Advances: r.advances,
		Meshes:   make([]snapshotMesh, 0, len(r.meshes)),
	}
	for _, mesh := range r.meshes {
		envelope.Meshes = append(envelope.Meshes, snapshotMesh{
			ID:            mesh.id,
			Revision:      mesh.revision,
			Depth:         mesh.depth,
			Cursor:        mesh.cursor,
			BaseVertices:  cloneVec3s(mesh.baseVertices),
			BaseFaces:     cloneFaces(mesh.baseFaces),
			Creases:       sortedEdgeKeys(mesh.creaseMarks),
			Vertices:      cloneVec3s(mesh.vertices),
			Faces:         cloneFaces(mesh.faces),
			ActiveCreases: sortedEdgeKeys(mesh.activeCreases),
		})
	}
	r.mu.Unlock()

	sort.Slice(envelope.Meshes, func(i, j int) bool {
		return envelope.Meshes[i].ID < envelope.Meshes[j].ID
	})
	return json.Marshal(envelope)
}

// Restore replaces the whole refiner state from a snapshot.
func (r *SubdivisionSurfaceRefiner) Restore(data []byte) error {
	if len(data) == 0 {
		return ErrBadSnapshot
	}

	var envelope snapshotEnvelope
	if err := json.Unmarshal(data, &envelope); err != nil {
		return ErrBadSnapshot
	}

	restored, err := restoredMeshes(envelope)
	if err != nil {
		return err
	}

	r.mu.Lock()
	defer r.mu.Unlock()
	for _, mesh := range restored {
		if mesh.depth > r.cfg.MaxDepth {
			return ErrBadSnapshot
		}
	}

	r.meshes = restored
	r.advances = envelope.Advances
	return nil
}

// Stats reports meshes, creases, committed advances and current totals.
func (r *SubdivisionSurfaceRefiner) Stats() RefinerStats {
	r.mu.Lock()
	defer r.mu.Unlock()

	stats := RefinerStats{
		Meshes:   len(r.meshes),
		Advances: r.advances,
	}
	for _, mesh := range r.meshes {
		stats.Creases += len(mesh.creaseMarks)
		stats.Vertices += len(mesh.vertices)
		stats.Faces += len(mesh.faces)
	}
	return stats
}

func validateMeshDescriptor(mesh MeshDescriptor) error {
	if strings.TrimSpace(mesh.ID) == "" || len(mesh.Faces) == 0 {
		return ErrInvalidMesh
	}
	for _, face := range mesh.Faces {
		if len(face.Verts) < 3 {
			return ErrInvalidMesh
		}
		for _, index := range face.Verts {
			if index < 0 || index >= len(mesh.Vertices) {
				return ErrInvalidMesh
			}
		}
	}
	return nil
}

func validateCommittedMesh(vertices []Vec3, faces []Face) error {
	if len(vertices) == 0 || len(faces) == 0 {
		return ErrBadSnapshot
	}
	for _, face := range faces {
		if len(face.Verts) < 3 {
			return ErrBadSnapshot
		}
		for _, index := range face.Verts {
			if index < 0 || index >= len(vertices) {
				return ErrBadSnapshot
			}
		}
	}
	return nil
}

func restoredMeshes(envelope snapshotEnvelope) (map[string]*meshRuntime, error) {
	if envelope.Magic != snapshotMagic || envelope.Version != snapshotVersion || envelope.Advances < 0 {
		return nil, ErrBadSnapshot
	}

	meshes := make(map[string]*meshRuntime, len(envelope.Meshes))
	committedCursors := 0
	for _, stored := range envelope.Meshes {
		if strings.TrimSpace(stored.ID) == "" {
			return nil, ErrBadSnapshot
		}
		if _, exists := meshes[stored.ID]; exists {
			return nil, ErrBadSnapshot
		}
		if stored.Depth < 1 || stored.Cursor < 0 || stored.Cursor > stored.Depth || stored.Revision < 0 {
			return nil, ErrBadSnapshot
		}
		if err := validateMeshDescriptor(MeshDescriptor{
			ID:       stored.ID,
			Vertices: stored.BaseVertices,
			Faces:    stored.BaseFaces,
		}); err != nil {
			return nil, ErrBadSnapshot
		}
		if err := validateCommittedMesh(stored.Vertices, stored.Faces); err != nil {
			return nil, err
		}

		baseEdges := edgeKeySet(stored.BaseFaces)
		creaseMarks := make(map[EdgeKey]struct{}, len(stored.Creases))
		for _, key := range stored.Creases {
			if normalizeEdgeKey(key.A, key.B) != key {
				return nil, ErrBadSnapshot
			}
			if _, exists := baseEdges[key]; !exists {
				return nil, ErrBadSnapshot
			}
			creaseMarks[key] = struct{}{}
		}

		currentEdges := edgeKeySet(stored.Faces)
		activeCreases := make(map[EdgeKey]struct{}, len(stored.ActiveCreases))
		for _, key := range stored.ActiveCreases {
			if normalizeEdgeKey(key.A, key.B) != key {
				return nil, ErrBadSnapshot
			}
			if _, exists := currentEdges[key]; !exists {
				return nil, ErrBadSnapshot
			}
			activeCreases[key] = struct{}{}
		}

		committedCursors += stored.Cursor
		meshes[stored.ID] = &meshRuntime{
			id:            stored.ID,
			revision:      stored.Revision,
			depth:         stored.Depth,
			cursor:        stored.Cursor,
			baseVertices:  cloneVec3s(stored.BaseVertices),
			baseFaces:     cloneFaces(stored.BaseFaces),
			creaseMarks:   creaseMarks,
			vertices:      cloneVec3s(stored.Vertices),
			faces:         cloneFaces(stored.Faces),
			activeCreases: activeCreases,
		}
	}
	if committedCursors > envelope.Advances {
		return nil, ErrBadSnapshot
	}
	return meshes, nil
}

func refineOnce(oldVertices []Vec3, oldFaces []Face, creaseSet map[EdgeKey]struct{}) *subdivisionOutput {
	faceCount := len(oldFaces)
	faceCenters := make([]Vec3, faceCount)
	for faceIndex, face := range oldFaces {
		faceCenters[faceIndex] = faceCenter(oldVertices, face.Verts)
	}

	edgeByKey := make(map[EdgeKey]*edgeInfo)
	edgeKeys := make([]EdgeKey, 0)
	for faceIndex, face := range oldFaces {
		sideCount := len(face.Verts)
		for edgeIndex := 0; edgeIndex < sideCount; edgeIndex++ {
			u := face.Verts[edgeIndex]
			v := face.Verts[(edgeIndex+1)%sideCount]
			key := normalizeEdgeKey(u, v)
			info, exists := edgeByKey[key]
			if !exists {
				info = &edgeInfo{key: key, adjacent: make(map[int]struct{})}
				edgeByKey[key] = info
				edgeKeys = append(edgeKeys, key)
			}
			info.adjacent[faceIndex] = struct{}{}
		}
	}

	sort.Slice(edgeKeys, func(i, j int) bool {
		if edgeKeys[i].A != edgeKeys[j].A {
			return edgeKeys[i].A < edgeKeys[j].A
		}
		return edgeKeys[i].B < edgeKeys[j].B
	})

	edgeCount := len(edgeKeys)
	edgePoints := make([]Vec3, edgeCount)
	edgeIDs := make(map[EdgeKey]int, edgeCount)
	for edgeIndex, key := range edgeKeys {
		info := edgeByKey[key]
		edgeIDs[key] = faceCount + edgeIndex

		_, markedCrease := creaseSet[key]
		if markedCrease || len(info.adjacent) == 1 {
			info.point = midpointVec3(oldVertices[key.A], oldVertices[key.B])
		} else {
			adjacentFaces := make([]int, 0, len(info.adjacent))
			for faceIndex := range info.adjacent {
				adjacentFaces = append(adjacentFaces, faceIndex)
			}
			sort.Ints(adjacentFaces)
			if len(adjacentFaces) == 2 {
				info.point = scaleVec3(addVec3(
					addVec3(oldVertices[key.A], oldVertices[key.B]),
					addVec3(faceCenters[adjacentFaces[0]], faceCenters[adjacentFaces[1]]),
				), 0.25)
			} else {
				info.point = midpointVec3(oldVertices[key.A], oldVertices[key.B])
			}
		}
		edgePoints[edgeIndex] = info.point
	}

	updatedVertices := updateOriginalVertices(oldVertices, oldFaces, faceCenters, edgeKeys, creaseSet)

	newVertices := make([]Vec3, 0, faceCount+edgeCount+len(oldVertices))
	newVertices = append(newVertices, faceCenters...)
	newVertices = append(newVertices, edgePoints...)
	newVertices = append(newVertices, updatedVertices...)

	oldVertexIDs := make([]int, len(oldVertices))
	for vertexIndex := range oldVertices {
		oldVertexIDs[vertexIndex] = faceCount + edgeCount + vertexIndex
	}

	childFaceCount := 0
	for _, face := range oldFaces {
		childFaceCount += len(face.Verts)
	}
	newFaces := make([]Face, 0, childFaceCount)
	nextCreases := make(map[EdgeKey]struct{})

	for faceIndex, face := range oldFaces {
		sideCount := len(face.Verts)
		for edgeIndex := 0; edgeIndex < sideCount; edgeIndex++ {
			u := face.Verts[edgeIndex]
			v := face.Verts[(edgeIndex+1)%sideCount]
			currentKey := normalizeEdgeKey(u, v)
			nextVertex := face.Verts[(edgeIndex+1)%sideCount]
			nextEdgeKey := normalizeEdgeKey(
				face.Verts[(edgeIndex+1)%sideCount],
				face.Verts[(edgeIndex+2)%sideCount],
			)

			newFaces = append(newFaces, Face{Verts: []int{
				faceIndex,
				edgeIDs[currentKey],
				oldVertexIDs[nextVertex],
				edgeIDs[nextEdgeKey],
			}})

			if _, marked := creaseSet[currentKey]; marked {
				nextCreases[normalizeEdgeKey(oldVertexIDs[u], edgeIDs[currentKey])] = struct{}{}
				nextCreases[normalizeEdgeKey(edgeIDs[currentKey], oldVertexIDs[v])] = struct{}{}
			}
		}
	}

	return &subdivisionOutput{
		vertices: newVertices,
		faces:    newFaces,
		creases:  nextCreases,
	}
}

func updateOriginalVertices(
	oldVertices []Vec3,
	oldFaces []Face,
	faceCenters []Vec3,
	edgeKeys []EdgeKey,
	creaseSet map[EdgeKey]struct{},
) []Vec3 {
	vertexCount := len(oldVertices)
	faceIncidence := make([]map[int]struct{}, vertexCount)
	edgeIncidence := make([]map[EdgeKey]struct{}, vertexCount)
	for vertexIndex := range oldVertices {
		faceIncidence[vertexIndex] = make(map[int]struct{})
		edgeIncidence[vertexIndex] = make(map[EdgeKey]struct{})
	}

	for faceIndex, face := range oldFaces {
		for _, vertexIndex := range face.Verts {
			faceIncidence[vertexIndex][faceIndex] = struct{}{}
		}
	}
	for _, key := range edgeKeys {
		edgeIncidence[key.A][key] = struct{}{}
		edgeIncidence[key.B][key] = struct{}{}
	}

	result := make([]Vec3, vertexCount)
	for vertexIndex, self := range oldVertices {
		adjacentFaceCount := len(faceIncidence[vertexIndex])
		creaseNeighbors := make([]int, 0)
		for key := range edgeIncidence[vertexIndex] {
			if _, marked := creaseSet[key]; marked {
				neighbor := key.B
				if key.A == vertexIndex {
					neighbor = key.B
				} else {
					neighbor = key.A
				}
				creaseNeighbors = append(creaseNeighbors, neighbor)
			}
		}
		sort.Ints(creaseNeighbors)

		if adjacentFaceCount <= 2 || len(creaseNeighbors) > 0 {
			result[vertexIndex] = updateCreasePosition(self, creaseNeighbors, oldVertices)
			continue
		}

		adjacentFaces := make([]int, 0, adjacentFaceCount)
		for faceIndex := range faceIncidence[vertexIndex] {
			adjacentFaces = append(adjacentFaces, faceIndex)
		}
		sort.Ints(adjacentFaces)

		faceSum := Vec3{}
		for _, faceIndex := range adjacentFaces {
			faceSum = addVec3(faceSum, faceCenters[faceIndex])
		}
		faceAverage := scaleVec3(faceSum, 1/float64(adjacentFaceCount))

		edgeMidpointSum := Vec3{}
		for _, key := range edgeKeys {
			if _, exists := edgeIncidence[vertexIndex][key]; !exists {
				continue
			}
			edgeMidpointSum = addVec3(edgeMidpointSum, midpointVec3(oldVertices[key.A], oldVertices[key.B]))
		}
		edgeAverage := scaleVec3(edgeMidpointSum, 1/float64(len(edgeIncidence[vertexIndex])))

		position := scaleVec3(self, float64(adjacentFaceCount-3)/float64(adjacentFaceCount))
		position = addVec3(position, scaleVec3(faceAverage, 1/float64(adjacentFaceCount)))
		position = addVec3(position, scaleVec3(edgeAverage, 2/float64(len(edgeIncidence[vertexIndex]))))
		result[vertexIndex] = position
	}
	return result
}

func updateCreasePosition(self Vec3, neighbors []int, oldVertices []Vec3) Vec3 {
	switch len(neighbors) {
	case 0:
		return self
	case 1:
		return scaleVec3(addVec3(scaleVec3(self, 7), oldVertices[neighbors[0]]), 1.0/8.0)
	case 2:
		return scaleVec3(addVec3(
			addVec3(oldVertices[neighbors[0]], scaleVec3(self, 6)),
			oldVertices[neighbors[1]],
		), 1.0/8.0)
	default:
		return self
	}
}

func normalizeEdgeKey(a, b int) EdgeKey {
	if a > b {
		a, b = b, a
	}
	return EdgeKey{A: a, B: b}
}

func cloneVec3s(input []Vec3) []Vec3 {
	if input == nil {
		return nil
	}
	output := make([]Vec3, len(input))
	copy(output, input)
	return output
}

func cloneFaces(input []Face) []Face {
	if input == nil {
		return nil
	}
	output := make([]Face, len(input))
	for index, face := range input {
		output[index] = Face{Verts: append([]int(nil), face.Verts...)}
	}
	return output
}

func cloneEdgeSet(input map[EdgeKey]struct{}) map[EdgeKey]struct{} {
	output := make(map[EdgeKey]struct{}, len(input))
	for key := range input {
		output[key] = struct{}{}
	}
	return output
}

func sortedEdgeKeys(set map[EdgeKey]struct{}) []EdgeKey {
	keys := make([]EdgeKey, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Slice(keys, func(i, j int) bool {
		if keys[i].A != keys[j].A {
			return keys[i].A < keys[j].A
		}
		return keys[i].B < keys[j].B
	})
	return keys
}

func edgeKeySet(faces []Face) map[EdgeKey]struct{} {
	set := make(map[EdgeKey]struct{})
	for _, face := range faces {
		sideCount := len(face.Verts)
		for index := 0; index < sideCount; index++ {
			set[normalizeEdgeKey(face.Verts[index], face.Verts[(index+1)%sideCount])] = struct{}{}
		}
	}
	return set
}

func edgeExistsInFaces(faces []Face, key EdgeKey) bool {
	_, exists := edgeKeySet(faces)[key]
	return exists
}

func faceCenter(vertices []Vec3, indices []int) Vec3 {
	var sum Vec3
	for _, index := range indices {
		sum = addVec3(sum, vertices[index])
	}
	return scaleVec3(sum, 1/float64(len(indices)))
}

func midpointVec3(a, b Vec3) Vec3 {
	return scaleVec3(addVec3(a, b), 0.5)
}

func addVec3(a, b Vec3) Vec3 {
	return Vec3{X: a.X + b.X, Y: a.Y + b.Y, Z: a.Z + b.Z}
}

func scaleVec3(value Vec3, factor float64) Vec3 {
	return Vec3{X: value.X * factor, Y: value.Y * factor, Z: value.Z * factor}
}
