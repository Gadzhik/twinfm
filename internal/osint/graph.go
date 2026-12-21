package osint

import (
	"bytes"
	"encoding/csv"
	"encoding/xml"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"regexp"
	"strings"

	"golang.org/x/image/font"
	"golang.org/x/image/font/basicfont"
	"golang.org/x/image/math/fixed"
)

// Graph is a case's links: each target looked up and what its reports
// named (domains, addresses, AS numbers, e-mail addresses), each link
// labelled with the report's section that names it. It grows with every
// report of the panel, so a domain, the IP its DNS gives, that IP's AS
// and the names on its certificates join up.
type Graph struct {
	nodes []*GraphNode
	index map[string]int
	edges []GraphEdge
	seen  map[GraphEdge]bool
}

type GraphNode struct {
	Kind  Kind
	Value string
}

type GraphEdge struct {
	From, To int
	Label    string
}

func NewGraph() *Graph { return &Graph{index: map[string]int{}, seen: map[GraphEdge]bool{}} }

func (g *Graph) node(k Kind, v string) int {
	key := string(k) + "\x00" + strings.ToLower(v)
	if i, ok := g.index[key]; ok {
		return i
	}
	g.nodes = append(g.nodes, &GraphNode{k, v})
	g.index[key] = len(g.nodes) - 1
	return len(g.nodes) - 1
}

func (g *Graph) link(a, b int, label string) {
	if a == b {
		return
	}
	e := GraphEdge{a, b, label}
	if g.seen[e] {
		return
	}
	g.seen[e] = true
	g.edges = append(g.edges, e)
}

func (g *Graph) Nodes() []GraphNode {
	out := make([]GraphNode, len(g.nodes))
	for i, n := range g.nodes {
		out[i] = *n
	}
	return out
}

func (g *Graph) Edges() []GraphEdge { return append([]GraphEdge(nil), g.edges...) }

// graphKinds are what a node may be: what can be looked up in turn, but
// links (a search's address is no finding).
var graphKinds = map[Kind]bool{KindDomain: true, KindIP: true, KindEmail: true, KindASN: true}

// graphSkip are sections and lines whose names are no findings about the
// target: the dates gathered again, explanations, a page's content rules
// naming the sites it loads from, the tools' credits.
var graphSkip = []string{TimelineTitle, "What the fields mean", "Key frames"}

var cidrTail = regexp.MustCompile(`^/\d{1,3}\b`)

// AddReport adds what a report on target names. A line's first finding
// is linked to the target; the others in the line to that first one
// ("203.0.113.10: AS64500 …" makes target → IP → AS).
func (g *Graph) AddReport(md string, kind Kind, target string) {
	if target == "" {
		return
	}
	root := g.node(kind, target)
	section := ""
	skip := false
	for _, l := range strings.Split(md, "\n") {
		l = strings.TrimSpace(l)
		if t, ok := strings.CutPrefix(l, "## "); ok {
			section = strings.TrimSpace(t)
			skip = false
			for _, s := range graphSkip {
				skip = skip || strings.HasPrefix(section, s)
			}
			continue
		}
		if skip || section == "" || strings.HasPrefix(l, "#") || strings.HasPrefix(l, "_") ||
			strings.HasPrefix(l, "- TwinFM:") || strings.HasPrefix(l, "- CSP:") || strings.HasPrefix(l, "- (") {
			continue
		}
		var first = -1
		for _, p := range Pivots(l, target) {
			if !graphKinds[p.Kind] {
				continue
			}
			v := p.Value
			if m := cidrTail.FindString(l[p.End:]); p.Kind == KindIP && m != "" {
				v += m // a network, not one address
			}
			n := g.node(p.Kind, v)
			if first < 0 {
				first = n
				g.link(root, n, section)
			} else {
				g.link(first, n, section)
			}
		}
	}
}

// --- exports ---

func (g *Graph) id(i int) string { return fmt.Sprintf("n%d", i) }

// GEXF is the graph for Gephi (GEXF 1.3).
func (g *Graph) GEXF() []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<gexf xmlns="http://gexf.net/1.3" version="1.3">` + "\n" + `<meta><creator>TwinFM</creator></meta>` + "\n")
	b.WriteString(`<graph defaultedgetype="directed">` + "\n" + `<attributes class="node"><attribute id="kind" title="kind" type="string"/></attributes>` + "\n<nodes>\n")
	for i, n := range g.nodes {
		fmt.Fprintf(&b, `<node id="%s" label="%s"><attvalues><attvalue for="kind" value="%s"/></attvalues></node>`+"\n", g.id(i), xmlAttr(n.Value), n.Kind)
	}
	b.WriteString("</nodes>\n<edges>\n")
	for i, e := range g.edges {
		fmt.Fprintf(&b, `<edge id="e%d" source="%s" target="%s" label="%s"/>`+"\n", i, g.id(e.From), g.id(e.To), xmlAttr(e.Label))
	}
	b.WriteString("</edges>\n</graph>\n</gexf>\n")
	return b.Bytes()
}

// GraphML is the graph for Gephi, yEd and Cytoscape.
func (g *Graph) GraphML() []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<graphml xmlns="http://graphml.graphdrawing.org/xmlns">` + "\n")
	b.WriteString(`<key id="label" for="node" attr.name="label" attr.type="string"/>` + "\n")
	b.WriteString(`<key id="kind" for="node" attr.name="kind" attr.type="string"/>` + "\n")
	b.WriteString(`<key id="relation" for="edge" attr.name="relation" attr.type="string"/>` + "\n")
	b.WriteString(`<graph edgedefault="directed">` + "\n")
	for i, n := range g.nodes {
		fmt.Fprintf(&b, `<node id="%s"><data key="label">%s</data><data key="kind">%s</data></node>`+"\n", g.id(i), xmlAttr(n.Value), n.Kind)
	}
	for _, e := range g.edges {
		fmt.Fprintf(&b, `<edge source="%s" target="%s"><data key="relation">%s</data></edge>`+"\n", g.id(e.From), g.id(e.To), xmlAttr(e.Label))
	}
	b.WriteString("</graph>\n</graphml>\n")
	return b.Bytes()
}

func xmlAttr(s string) string {
	var b bytes.Buffer
	xml.EscapeText(&b, []byte(s))
	return strings.ReplaceAll(b.String(), `"`, "&#34;")
}

// maltegoTypes are Maltego's standard entities for each kind.
var maltegoTypes = map[Kind]string{KindDomain: "maltego.Domain", KindIP: "maltego.IPv4Address", KindEmail: "maltego.EmailAddress", KindASN: "maltego.AS",
	KindUsername: "maltego.Alias", KindPhone: "maltego.PhoneNumber", KindURL: "maltego.URL", KindHash: "maltego.Hash", KindFile: "maltego.File"}

// MaltegoCSV is one row a link, for Maltego's Import Graph from Table:
// the source and target columns are mapped to the entity types the type
// columns name, the relation is the link's label.
func (g *Graph) MaltegoCSV() []byte {
	var b bytes.Buffer
	w := csv.NewWriter(&b)
	w.Write([]string{"source type", "source", "relation", "target type", "target"})
	typ := func(n *GraphNode) string {
		if t := maltegoTypes[n.Kind]; t != "" {
			if n.Kind == KindIP && strings.Contains(n.Value, ":") {
				return "maltego.IPv6Address"
			}
			return t
		}
		return "maltego.Phrase"
	}
	for _, e := range g.edges {
		f, t := g.nodes[e.From], g.nodes[e.To]
		w.Write([]string{typ(f), csvCell(f.Value), csvCell(e.Label), typ(t), csvCell(t.Value)})
	}
	w.Flush()
	return b.Bytes()
}

// csvCell keeps a spreadsheet from reading a value as a formula.
func csvCell(s string) string {
	if s != "" && strings.ContainsRune("=+-@\t\r", rune(s[0])) {
		return "'" + s
	}
	return s
}

// --- the picture ---

var kindColors = map[Kind]color.RGBA{
	KindDomain: {0x2f, 0x6f, 0xd6, 255}, KindIP: {0xd9, 0x7a, 0x1d, 255}, KindASN: {0x8a, 0x4f, 0xc7, 255},
	KindEmail: {0x2e, 0x9e, 0x5b, 255},
}

// PNG draws the graph as a tree around the first target: each node gets
// a share of the circle as large as the leaves under it, its children
// lie within it on the next ring, so what one thing leads to stays
// together. A link that is not in the tree (a second way to the same
// node) is drawn too. Colours tell the kind: domain blue, IP orange, AS
// violet, e-mail green, others grey.
func (g *Graph) PNG() []byte {
	n := len(g.nodes)
	if n == 0 {
		return nil
	}
	adj := make([][]int, n)
	for _, e := range g.edges {
		adj[e.From] = append(adj[e.From], e.To)
		adj[e.To] = append(adj[e.To], e.From)
	}
	// the tree: breadth first from node 0, then from each part not
	// reached (another target of the case), all under a centre
	const centre = -1
	parent := make([]int, n)
	children := map[int][]int{}
	seen := make([]bool, n)
	var roots []int
	for s := 0; s < n; s++ {
		if seen[s] {
			continue
		}
		seen[s] = true
		roots = append(roots, s)
		parent[s] = centre
		q := []int{s}
		for len(q) > 0 {
			c := q[0]
			q = q[1:]
			for _, x := range adj[c] {
				if !seen[x] {
					seen[x], parent[x] = true, c
					children[c] = append(children[c], x)
					q = append(q, x)
				}
			}
		}
	}
	children[centre] = roots
	leaves := map[int]int{}
	var count func(int) int
	count = func(v int) int {
		if len(children[v]) == 0 {
			leaves[v] = 1
			return 1
		}
		t := 0
		for _, c := range children[v] {
			t += count(c)
		}
		leaves[v] = t
		return t
	}
	count(centre)
	const ring = 190.0
	pos := make([][2]float64, n)
	maxDepth := 0
	var place func(v int, lo, hi float64, r float64)
	place = func(v int, lo, hi, r float64) {
		if v != centre {
			a := (lo + hi) / 2
			pos[v] = [2]float64{r * math.Cos(a), r * math.Sin(a)}
			maxDepth = max(maxDepth, int(r/ring))
		}
		at := lo
		for _, c := range children[v] {
			w := (hi - lo) * float64(leaves[c]) / float64(leaves[v])
			place(c, at, at+w, r+ring)
			at += w
		}
	}
	if len(roots) == 1 {
		// one target: it is the centre
		place(0, 0, 2*math.Pi, 0)
	} else {
		place(centre, 0, 2*math.Pi, 0)
	}
	d := &font.Drawer{Src: image.NewUniform(color.RGBA{0x20, 0x20, 0x20, 255}), Face: basicfont.Face7x13}
	labels := make([]string, n)
	minX, minY, maxX, maxY := math.Inf(1), math.Inf(1), math.Inf(-1), math.Inf(-1)
	for i, nd := range g.nodes {
		l := nd.Value
		if len(l) > 40 {
			l = l[:39] + "…"
		}
		labels[i] = l
		w := float64(d.MeasureString(l).Round())
		minX, maxX = math.Min(minX, pos[i][0]-w/2), math.Max(maxX, pos[i][0]+w/2)
		minY, maxY = math.Min(minY, pos[i][1]-14), math.Max(maxY, pos[i][1]+30)
	}
	const margin = 30
	W, H := int(maxX-minX)+2*margin, int(maxY-minY)+2*margin
	off := [2]float64{margin - minX, margin - minY}
	for i := range pos {
		pos[i][0] += off[0]
		pos[i][1] += off[1]
	}
	img := image.NewRGBA(image.Rect(0, 0, W, H))
	for i := range img.Pix {
		img.Pix[i] = 255
	}
	d.Dst = img
	grey := color.RGBA{0xb0, 0xb0, 0xb0, 255}
	for _, e := range g.edges {
		line(img, pos[e.From], pos[e.To], grey)
	}
	for i, nd := range g.nodes {
		c, ok := kindColors[nd.Kind]
		if !ok {
			c = color.RGBA{0x70, 0x70, 0x70, 255}
		}
		rad := 7.0
		if i == 0 {
			rad = 11
		}
		disc(img, pos[i], rad, c)
		w := d.MeasureString(labels[i]).Round()
		d.Dot = fixed.P(int(pos[i][0])-w/2, int(pos[i][1]+rad)+14)
		d.DrawString(labels[i])
	}
	var b bytes.Buffer
	png.Encode(&b, img)
	return b.Bytes()
}

func line(img *image.RGBA, a, b [2]float64, c color.RGBA) {
	steps := int(math.Max(math.Abs(b[0]-a[0]), math.Abs(b[1]-a[1])))
	for s := 0; s <= steps; s++ {
		t := float64(s) / float64(max(steps, 1))
		img.SetRGBA(int(a[0]+(b[0]-a[0])*t), int(a[1]+(b[1]-a[1])*t), c)
	}
}

func disc(img *image.RGBA, p [2]float64, r float64, c color.RGBA) {
	for y := -r; y <= r; y++ {
		for x := -r; x <= r; x++ {
			if x*x+y*y <= r*r {
				img.SetRGBA(int(p[0]+x), int(p[1]+y), c)
			}
		}
	}
}
