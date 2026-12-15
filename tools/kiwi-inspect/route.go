package main

import (
	"container/heap"
	"fmt"
	"math"
	"sort"
)

// NodeKey uniquely identifies a junction across multiple STDKIR.KWI routing blocks.
type NodeKey struct {
	BlockID uint16
	NodeIdx uint16
}

// GraphEdge represents a directed edge in the combined RoutingGraph.
type GraphEdge struct {
	EdgeSlot      int
	To            NodeKey
	LinkIdx       int
	AllDataLinkID uint32
	SubLinkCount  uint16
	RoadClass     uint16
	LengthMeters  float64
	SpeedKmh      float64
	WeightFastSec float64
	Passable      bool
	DirBit        uint8
}

// GraphNode represents a junction inside the combined RoutingGraph.
type GraphNode struct {
	Key         NodeKey
	Lat         float64
	Lon         float64
	IsBoundary  bool
	Edges       []GraphEdge
	ProhibTurns map[int]map[int]bool // fromEdgeSlot -> toEdgeSlot -> true
}

// RoutingGraph holds stitched directed graphs from one or more STDKIR.KWI RoutingBlocks.
type RoutingGraph struct {
	Blocks map[uint16]*RoutingBlock
	Nodes  map[NodeKey]*GraphNode
}

// RouteStep represents one traversed graph edge along a computed route.
type RouteStep struct {
	From          NodeKey
	To            NodeKey
	FromLat       float64
	FromLon       float64
	ToLat         float64
	ToLon         float64
	AllDataLinkID uint32
	SubLinkCount  uint16
	RoadClass     uint16
	LengthMeters  float64
	TimeSeconds   float64
	StreetName    string
	NameSource    string // "link_id" or "geo" or ""
}

// RouteResult summarizes the shortest/fastest path between two coordinates.
type RouteResult struct {
	Mode              string
	StartSnapDistM    float64
	EndSnapDistM      float64
	TotalMeters       float64
	TotalSeconds      float64
	BlockedTurnsSeen  int
	Steps             []RouteStep
	Points            [][2]float64 // ordered (Lat, Lon) waypoints along the route
}

// BuildRoutingGraph constructs a stitched directed graph from decoded STDKIR.KWI RoutingBlocks.
func BuildRoutingGraph(blocks []*RoutingBlock) *RoutingGraph {
	g := &RoutingGraph{
		Blocks: make(map[uint16]*RoutingBlock, len(blocks)),
		Nodes:  make(map[NodeKey]*GraphNode),
	}
	for _, b := range blocks {
		if b != nil {
			g.Blocks[b.BlockID] = b
		}
	}

	// Pass 1: register all nodes with their WGS84 coordinates and prohibited turns.
	for _, b := range blocks {
		if b == nil {
			continue
		}
		for ni, nd := range b.Nodes {
			nk := NodeKey{BlockID: b.BlockID, NodeIdx: uint16(ni)}
			ptMap := make(map[int]map[int]bool)
			for _, pt := range nd.ProhibTurns {
				if ptMap[pt.FromEdge] == nil {
					ptMap[pt.FromEdge] = make(map[int]bool)
				}
				ptMap[pt.FromEdge][pt.ToEdge] = true
			}
			g.Nodes[nk] = &GraphNode{
				Key:         nk,
				Lat:         nd.Lat,
				Lon:         nd.Lon,
				IsBoundary:  (nd.FlagsB0 & 0x02) != 0,
				ProhibTurns: ptMap,
			}
		}
	}

	// Pass 2: wire directed edges (intra-block and cross-block via TargetBlockID).
	for _, b := range blocks {
		if b == nil {
			continue
		}
		for ni, nd := range b.Nodes {
			nk := NodeKey{BlockID: b.BlockID, NodeIdx: uint16(ni)}
			gn := g.Nodes[nk]
			for ei, edge := range nd.Edges {
				dstBlockID := b.BlockID
				if edge.IsBoundary {
					dstBlockID = edge.TargetBlockID
				}
				dstKey := NodeKey{BlockID: dstBlockID, NodeIdx: edge.TargetNode}
				if _, ok := g.Nodes[dstKey]; !ok {
					continue
				}
				if int(edge.LinkIdx) >= len(b.Links) {
					continue
				}
				lnk := b.Links[edge.LinkIdx]
				passable := lnk.IsPassable(edge.DirBit)
				lenM := float64(lnk.LengthMeters)
				if lenM <= 0 {
					dstNode := g.Nodes[dstKey]
					lenM = HaversineMeters(gn.Lat, gn.Lon, dstNode.Lat, dstNode.Lon)
				}
				spd := lnk.SpeedKmh()
				timeSec := lenM / (spd / 3.6)

				gn.Edges = append(gn.Edges, GraphEdge{
					EdgeSlot:      ei,
					To:            dstKey,
					LinkIdx:       int(edge.LinkIdx),
					AllDataLinkID: lnk.AllDataLinkID,
					SubLinkCount:  lnk.SubLinkCount,
					RoadClass:     lnk.RoadClass,
					LengthMeters:  lenM,
					SpeedKmh:      spd,
					WeightFastSec: timeSec,
					Passable:      passable,
					DirBit:        edge.DirBit,
				})
			}
		}
	}

	// Pass 3: add 0-meter spatial stitching transfers between boundary nodes in different blocks sharing exact coordinates (<15m).
	type gridCell struct {
		latBucket int
		lonBucket int
	}
	bndBuckets := make(map[gridCell][]*GraphNode)
	for _, gn := range g.Nodes {
		if !gn.IsBoundary {
			continue
		}
		c := gridCell{
			latBucket: int(math.Round(gn.Lat * 4000)),
			lonBucket: int(math.Round(gn.Lon * 4000)),
		}
		bndBuckets[c] = append(bndBuckets[c], gn)
	}
	for _, bucket := range bndBuckets {
		if len(bucket) < 2 {
			continue
		}
		for i := 0; i < len(bucket); i++ {
			for j := i + 1; j < len(bucket); j++ {
				a, b := bucket[i], bucket[j]
				if a.Key.BlockID == b.Key.BlockID {
					continue
				}
				if HaversineMeters(a.Lat, a.Lon, b.Lat, b.Lon) <= 15.0 {
					a.Edges = append(a.Edges, GraphEdge{
						EdgeSlot:      -1,
						To:            b.Key,
						LengthMeters:  0.1,
						WeightFastSec: 0.01,
						Passable:      true,
					})
					b.Edges = append(b.Edges, GraphEdge{
						EdgeSlot:      -1,
						To:            a.Key,
						LengthMeters:  0.1,
						WeightFastSec: 0.01,
						Passable:      true,
					})
				}
			}
		}
	}

	return g
}

// NearestNode returns the routable graph node closest to (lat, lon) and distance in meters.
func (g *RoutingGraph) NearestNode(lat, lon float64) (NodeKey, float64, bool) {
	var bestKey NodeKey
	bestDist := math.Inf(1)
	found := false
	for k, nd := range g.Nodes {
		if len(nd.Edges) == 0 || (nd.Lat == 0 && nd.Lon == 0) {
			continue
		}
		d := HaversineMeters(lat, lon, nd.Lat, nd.Lon)
		if d < bestDist {
			bestDist = d
			bestKey = k
			found = true
		}
	}
	return bestKey, bestDist, found
}

type routeState struct {
	node   NodeKey
	inSlot int
}

type pqItem struct {
	state routeState
	cost  float64
	index int
}

type routePQ []*pqItem

func (pq routePQ) Len() int           { return len(pq) }
func (pq routePQ) Less(i, j int) bool { return pq[i].cost < pq[j].cost }
func (pq routePQ) Swap(i, j int) {
	pq[i], pq[j] = pq[j], pq[i]
	pq[i].index = i
	pq[j].index = j
}
func (pq *routePQ) Push(x any) {
	item := x.(*pqItem)
	item.index = len(*pq)
	*pq = append(*pq, item)
}
func (pq *routePQ) Pop() any {
	old := *pq
	n := len(old)
	item := old[n-1]
	old[n-1] = nil
	item.index = -1
	*pq = old[:n-1]
	return item
}

// ComputeRoute finds the optimal legal path respecting STDKIR one-way DirFlags and SF1 ProhibTurns.
// mode may be "fastest" (default) or "shortest".
func ComputeRoute(g *RoutingGraph, startLat, startLon, endLat, endLon float64, mode string) (*RouteResult, error) {
	if g == nil || len(g.Nodes) == 0 {
		return nil, fmt.Errorf("empty routing graph")
	}
	if mode == "" {
		mode = "fastest"
	}
	startKey, startSnap, ok1 := g.NearestNode(startLat, startLon)
	endKey, endSnap, ok2 := g.NearestNode(endLat, endLon)
	if !ok1 || !ok2 {
		return nil, fmt.Errorf("unable to snap start/end coordinates to graph nodes")
	}

	type prevInfo struct {
		prevState routeState
		edge      GraphEdge
		hasPrev   bool
	}

	startState := routeState{node: startKey, inSlot: -1}
	dist := map[routeState]float64{startState: 0}
	prev := make(map[routeState]prevInfo)
	pq := &routePQ{}
	heap.Init(pq)
	heap.Push(pq, &pqItem{state: startState, cost: 0})

	var goalState routeState
	goalFound := false
	blockedSeen := make(map[uint64]bool)

	for pq.Len() > 0 {
		cur := heap.Pop(pq).(*pqItem)
		if cur.cost > dist[cur.state] {
			continue
		}
		if cur.state.node == endKey {
			goalState = cur.state
			goalFound = true
			break
		}

		gn := g.Nodes[cur.state.node]
		if gn == nil {
			continue
		}
		var bannedOut map[int]bool
		if cur.state.inSlot >= 0 {
			bannedOut = gn.ProhibTurns[cur.state.inSlot]
		}

		for _, edge := range gn.Edges {
			if !edge.Passable {
				continue
			}
			if bannedOut != nil && edge.EdgeSlot >= 0 && bannedOut[edge.EdgeSlot] {
				turnID := (uint64(cur.state.node.BlockID) << 48) | (uint64(cur.state.node.NodeIdx) << 32) |
					(uint64(cur.state.inSlot) << 16) | uint64(edge.EdgeSlot)
				blockedSeen[turnID] = true
				continue
			}

			stepCost := edge.WeightFastSec
			if mode == "shortest" {
				stepCost = edge.LengthMeters
			}
			nextCost := cur.cost + stepCost

			// Resolve incoming EdgeSlot at destination node so turn restrictions apply accurately at v.
			inSlotAtDst := resolveIncomingSlot(g.Nodes[edge.To], cur.state.node, edge)
			nextState := routeState{node: edge.To, inSlot: inSlotAtDst}

			if prevCost, seen := dist[nextState]; !seen || nextCost < prevCost {
				dist[nextState] = nextCost
				prev[nextState] = prevInfo{
					prevState: cur.state,
					edge:      edge,
					hasPrev:   true,
				}
				heap.Push(pq, &pqItem{state: nextState, cost: nextCost})
			}
		}
	}

	if !goalFound {
		return nil, fmt.Errorf("no connected route found from (%.5f, %.5f) to (%.5f, %.5f)", startLat, startLon, endLat, endLon)
	}

	// Reconstruct path in forward order.
	var revSteps []RouteStep
	cur := goalState
	for cur != startState {
		pi, ok := prev[cur]
		if !ok || !pi.hasPrev {
			break
		}
		u := g.Nodes[pi.prevState.node]
		v := g.Nodes[cur.node]
		revSteps = append(revSteps, RouteStep{
			From:          pi.prevState.node,
			To:            cur.node,
			FromLat:       u.Lat,
			FromLon:       u.Lon,
			ToLat:         v.Lat,
			ToLon:         v.Lon,
			AllDataLinkID: pi.edge.AllDataLinkID,
			SubLinkCount:  pi.edge.SubLinkCount,
			RoadClass:     pi.edge.RoadClass,
			LengthMeters:  pi.edge.LengthMeters,
			TimeSeconds:   pi.edge.WeightFastSec,
		})
		cur = pi.prevState
	}

	steps := make([]RouteStep, 0, len(revSteps))
	pts := make([][2]float64, 0, len(revSteps)+1)
	var totalM, totalS float64
	for i := len(revSteps) - 1; i >= 0; i-- {
		st := revSteps[i]
		steps = append(steps, st)
		if len(pts) == 0 {
			pts = append(pts, [2]float64{st.FromLat, st.FromLon})
		}
		pts = append(pts, [2]float64{st.ToLat, st.ToLon})
		totalM += st.LengthMeters
		totalS += st.TimeSeconds
	}
	if len(pts) == 0 {
		sn := g.Nodes[startKey]
		pts = append(pts, [2]float64{sn.Lat, sn.Lon})
	}

	return &RouteResult{
		Mode:             mode,
		StartSnapDistM:   startSnap,
		EndSnapDistM:     endSnap,
		TotalMeters:      totalM,
		TotalSeconds:     totalS,
		BlockedTurnsSeen: len(blockedSeen),
		Steps:            steps,
		Points:           pts,
	}, nil
}

func resolveIncomingSlot(dst *GraphNode, fromKey NodeKey, used GraphEdge) int {
	if dst == nil || used.EdgeSlot < 0 {
		return -1
	}
	for _, e := range dst.Edges {
		if e.EdgeSlot >= 0 && e.To == fromKey && e.AllDataLinkID == used.AllDataLinkID {
			return e.EdgeSlot
		}
	}
	for _, e := range dst.Edges {
		if e.EdgeSlot >= 0 && e.To == fromKey {
			return e.EdgeSlot
		}
	}
	return -1
}

// AttachStreetNames matches RouteSteps against ALLDATA.KWI Frame 0 GlobalLinkID (and nearby named geometry fallback).
func AttachStreetNames(res *RouteResult, parcels []*KiwiParcel) (exactLinkMatches int, geoFallbackMatches int) {
	if res == nil || len(res.Steps) == 0 || len(parcels) == 0 {
		return 0, 0
	}

	dLat, dLon := inferParcelGeoSpan(parcels)
	spanX, spanY := inferLocalExtent(parcels)

	byLinkID := make(map[uint32]string)
	type geoRoad struct {
		midLat float64
		midLon float64
		name   string
	}
	var geoRoads []geoRoad

	for _, p := range parcels {
		for _, rd := range p.Roads {
			if rd.StreetName == "" {
				continue
			}
			rm := rd.RoutingMeta()
			if rm.GlobalLinkID != 0 {
				if _, exists := byLinkID[rm.GlobalLinkID]; !exists {
					byLinkID[rm.GlobalLinkID] = rd.StreetName
				}
			}
			if len(rd.Points) > 0 {
				mid := rd.Points[len(rd.Points)/2]
				lat := p.Lat + (float64(mid.Y)/float64(spanY))*dLat
				lon := p.Lon + (float64(mid.X)/float64(spanX))*dLon
				geoRoads = append(geoRoads, geoRoad{midLat: lat, midLon: lon, name: rd.StreetName})
			}
		}
	}

	for i := range res.Steps {
		st := &res.Steps[i]
		if st.AllDataLinkID != 0 {
			if name, ok := byLinkID[st.AllDataLinkID]; ok {
				st.StreetName = name
				st.NameSource = "link_id"
				exactLinkMatches++
				continue
			}
		}
		if st.LengthMeters < 1.0 {
			continue
		}
		midLat := (st.FromLat + st.ToLat) * 0.5
		midLon := (st.FromLon + st.ToLon) * 0.5
		bestDist := 120.0
		bestName := ""
		for _, gr := range geoRoads {
			d := HaversineMeters(midLat, midLon, gr.midLat, gr.midLon)
			if d < bestDist {
				bestDist = d
				bestName = gr.name
			}
		}
		if bestName != "" {
			st.StreetName = bestName
			st.NameSource = "geo"
			geoFallbackMatches++
		}
	}
	return exactLinkMatches, geoFallbackMatches
}

// RouteSummaryLines condenses consecutive route steps sharing the same street name for readable display.
func RouteSummaryLines(res *RouteResult) []string {
	if res == nil || len(res.Steps) == 0 {
		return nil
	}
	type leg struct {
		label string
		cls   uint16
		distM float64
		timeS float64
		hops  int
	}
	var legs []leg
	for _, st := range res.Steps {
		if st.LengthMeters < 1.0 {
			continue
		}
		lbl := st.StreetName
		if lbl == "" {
			lbl = fmt.Sprintf("Road class 0x%04X", st.RoadClass)
		}
		if len(legs) > 0 && legs[len(legs)-1].label == lbl {
			legs[len(legs)-1].distM += st.LengthMeters
			legs[len(legs)-1].timeS += st.TimeSeconds
			legs[len(legs)-1].hops++
		} else {
			legs = append(legs, leg{label: lbl, cls: st.RoadClass, distM: st.LengthMeters, timeS: st.TimeSeconds, hops: 1})
		}
	}
	out := make([]string, 0, len(legs))
	for i, l := range legs {
		out = append(out, fmt.Sprintf("%2d. %-34s %6.0f m (%2d seg, class 0x%04X)", i+1, l.label, l.distM, l.hops, l.cls))
	}
	return out
}

// HaversineMeters computes great-circle distance in meters between two WGS84 points.
func HaversineMeters(lat1, lon1, lat2, lon2 float64) float64 {
	const earthR = 6371000.0
	rad := math.Pi / 180.0
	dLat := (lat2 - lat1) * rad
	dLon := (lon2 - lon1) * rad
	a := math.Sin(dLat*0.5)*math.Sin(dLat*0.5) +
		math.Cos(lat1*rad)*math.Cos(lat2*rad)*math.Sin(dLon*0.5)*math.Sin(dLon*0.5)
	return earthR * 2.0 * math.Atan2(math.Sqrt(a), math.Sqrt(1.0-a))
}

// RoadClassName returns a short human-readable description of an STDKIR Subframe 2 RoadClass code.
func RoadClassName(cls uint16) string {
	switch cls {
	case 0x0C00:
		return "Autobahn"
	case 0x6800:
		return "Express/Ramp"
	case 0x2800:
		return "Primary"
	case 0x0800:
		return "Arterial"
	default:
		return fmt.Sprintf("0x%04X", cls)
	}
}

// MergeNamedRouteStreets returns unique ordered street names along the route.
func MergeNamedRouteStreets(res *RouteResult) []string {
	if res == nil {
		return nil
	}
	seen := make(map[string]struct{})
	var out []string
	for _, st := range res.Steps {
		if st.StreetName == "" {
			continue
		}
		if _, dup := seen[st.StreetName]; !dup {
			seen[st.StreetName] = struct{}{}
			out = append(out, st.StreetName)
		}
	}
	sort.Strings(out)
	return out
}
