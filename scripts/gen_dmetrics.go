//go:build ignore

package main

import (
	"bufio"
	"bytes"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

type pkgMetrics struct {
	ImportPath string
	Label      string
	ShortName  string
	Ca         int
	Ce         int
	I          float64
	Na         int
	Nc         int
	A          float64
	D          float64
}

type palette struct {
	Name          string
	Bg            string
	Border        string
	PanelBg       string
	PanelBorder   string
	HeaderBg      string
	Text          string
	Muted         string
	Grid          string
	Axis          string
	MainSeq       string
	IdealBand     string
	PainZone      string
	UselessZone   string
	Good          string
	Warn          string
	Bad           string
	RowAlt        string
	BadgeBg       string
	Leader        string
	LabelHalo     string
}

var lightPalette = palette{
	Name:        "light",
	Bg:          "#ffffff",
	Border:      "#d0d7de",
	PanelBg:     "#f6f8fa",
	PanelBorder: "#d8dee4",
	HeaderBg:    "#f6f8fa",
	Text:        "#1f2328",
	Muted:       "#59636e",
	Grid:        "#e5e9f0",
	Axis:        "#8c959f",
	MainSeq:     "#0969da",
	IdealBand:   "#0969da",
	PainZone:    "#cf222e",
	UselessZone: "#9a6700",
	Good:        "#1a7f37",
	Warn:        "#9a6700",
	Bad:         "#cf222e",
	RowAlt:      "#ffffff",
	BadgeBg:     "#ffffff",
	Leader:      "#8c959f",
	LabelHalo:   "#f6f8fa",
}

var darkPalette = palette{
	Name:        "dark",
	Bg:          "#0d1117",
	Border:      "#30363d",
	PanelBg:     "#161b22",
	PanelBorder: "#30363d",
	HeaderBg:    "#161b22",
	Text:        "#e6edf3",
	Muted:       "#8b949e",
	Grid:        "#21262d",
	Axis:        "#484f58",
	MainSeq:     "#58a6ff",
	IdealBand:   "#58a6ff",
	PainZone:    "#f85149",
	UselessZone: "#d29922",
	Good:        "#3fb950",
	Warn:        "#d29922",
	Bad:         "#f85149",
	RowAlt:      "#0d1117",
	BadgeBg:     "#0d1117",
	Leader:      "#6e7681",
	LabelHalo:   "#161b22",
}

type rect struct {
	X1, Y1, X2, Y2 float64
}

func (r rect) intersects(o rect) bool {
	return r.X1 < o.X2 && r.X2 > o.X1 && r.Y1 < o.Y2 && r.Y2 > o.Y1
}

func (r rect) pad(p float64) rect {
	return rect{r.X1 - p, r.Y1 - p, r.X2 + p, r.Y2 + p}
}

type pointCluster struct {
	I        float64
	A        float64
	D        float64
	PX       float64
	PY       float64
	Packages []pkgMetrics
}

type placedLabel struct {
	Cluster pointCluster
	Lines   []string
	Box     rect
	TextX   float64
	TextY   float64
	Anchor  string
	LX1     float64
	LY1     float64
	LX2     float64
	LY2     float64
}

func main() {
	modPath, err := readModulePath("go.mod")
	if err != nil {
		fatalf("read go.mod: %v", err)
	}

	metrics, cycles, err := analyzeModule(".", modPath)
	if err != nil {
		fatalf("analyze module: %v", err)
	}
	if len(metrics) == 0 {
		fatalf("no Go packages found")
	}

	avgD := 0.0
	maxCe := 0
	maxCePkg := ""
	for _, m := range metrics {
		avgD += m.D
		if m.Ce > maxCe {
			maxCe = m.Ce
			maxCePkg = m.ShortName
		}
	}
	avgD /= float64(len(metrics))

	fmt.Printf("Analyzed %d packages (avg D = %.2f, max Ce = %d [%s], cycles = %d)\n",
		len(metrics), avgD, maxCe, maxCePkg, cycles)
	fmt.Printf("%-20s %3s %3s %6s %4s %4s %6s %6s\n", "Package", "Ca", "Ce", "I", "Na", "Nc", "A", "D")
	for _, m := range metrics {
		fmt.Printf("%-20s %3d %3d %6.2f %4d %4d %6.2f %6.2f\n",
			m.Label, m.Ca, m.Ce, m.I, m.Na, m.Nc, m.A, m.D)
	}

	if err := os.MkdirAll(filepath.Join("docs", "public"), 0o755); err != nil {
		fatalf("mkdir docs/public: %v", err)
	}

	outputs := []struct {
		path string
		pal  palette
	}{
		{filepath.Join("docs", "public", "d-metrics.svg"), lightPalette},
		{filepath.Join("docs", "public", "d-metrics-dark.svg"), darkPalette},
	}

	for _, out := range outputs {
		svg := renderSVG(metrics, avgD, maxCe, cycles, out.pal)
		if err := os.WriteFile(out.path, []byte(svg), 0o644); err != nil {
			fatalf("write %s: %v", out.path, err)
		}
		fmt.Printf("Wrote %s (%d bytes)\n", out.path, len(svg))
	}
}

func fatalf(format string, args ...any) {
	fmt.Fprintf(os.Stderr, "gen_dmetrics: "+format+"\n", args...)
	os.Exit(1)
}

func readModulePath(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close()

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if strings.HasPrefix(line, "module ") {
			fields := strings.Fields(line)
			if len(fields) >= 2 {
				return fields[1], nil
			}
		}
	}
	if err := sc.Err(); err != nil {
		return "", err
	}
	return "", fmt.Errorf("module directive not found in %s", path)
}

func analyzeModule(rootDir, modPath string) ([]pkgMetrics, int, error) {
	type rawPkg struct {
		importPath string
		relDir     string
		imports    map[string]struct{}
		types      map[string]bool // typeName -> isInterface
	}

	pkgByImport := make(map[string]*rawPkg)
	fset := token.NewFileSet()

	skipDirs := map[string]bool{
		".git":      true,
		"docs":      true,
		"node_modules": true,
		"scripts":   true,
		"packaging": true,
		"nix":       true,
		"certs":     true,
		"readme":    true,
	}

	err := filepath.WalkDir(rootDir, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			name := d.Name()
			if path != rootDir && (strings.HasPrefix(name, ".") || skipDirs[name]) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(d.Name(), ".go") || strings.HasSuffix(d.Name(), "_test.go") {
			return nil
		}

		dir := filepath.Dir(path)
		rel, err := filepath.Rel(rootDir, dir)
		if err != nil {
			return err
		}
		relSlash := filepath.ToSlash(rel)
		impPath := modPath
		if relSlash != "." {
			impPath = modPath + "/" + relSlash
		}

		rp, ok := pkgByImport[impPath]
		if !ok {
			rp = &rawPkg{
				importPath: impPath,
				relDir:     relSlash,
				imports:    make(map[string]struct{}),
				types:      make(map[string]bool),
			}
			pkgByImport[impPath] = rp
		}

		fileAst, err := parser.ParseFile(fset, path, nil, 0)
		if err != nil {
			return fmt.Errorf("parse %s: %w", path, err)
		}

		for _, imp := range fileAst.Imports {
			v := strings.Trim(imp.Path.Value, `"`)
			if v == modPath || strings.HasPrefix(v, modPath+"/") {
				rp.imports[v] = struct{}{}
			}
		}

		for _, decl := range fileAst.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.TYPE {
				continue
			}
			for _, spec := range gen.Specs {
				ts, ok := spec.(*ast.TypeSpec)
				if !ok {
					continue
				}
				_, isIfc := ts.Type.(*ast.InterfaceType)
				if prev, exists := rp.types[ts.Name.Name]; exists {
					rp.types[ts.Name.Name] = prev || isIfc
				} else {
					rp.types[ts.Name.Name] = isIfc
				}
			}
		}
		return nil
	})
	if err != nil {
		return nil, 0, err
	}

	ca := make(map[string]int, len(pkgByImport))
	ce := make(map[string]int, len(pkgByImport))
	adj := make(map[string][]string, len(pkgByImport))

	for impPath, rp := range pkgByImport {
		for target := range rp.imports {
			if target == impPath {
				continue
			}
			if _, exists := pkgByImport[target]; exists {
				ce[impPath]++
				ca[target]++
				adj[impPath] = append(adj[impPath], target)
			}
		}
		sort.Strings(adj[impPath])
	}

	cycles := countCycles(adj, pkgByImport)

	out := make([]pkgMetrics, 0, len(pkgByImport))
	for impPath, rp := range pkgByImport {
		nc := len(rp.types)
		na := 0
		for _, isIfc := range rp.types {
			if isIfc {
				na++
			}
		}
		pCa := ca[impPath]
		pCe := ce[impPath]
		instability := 0.0
		if pCa+pCe > 0 {
			instability = float64(pCe) / float64(pCa+pCe)
		}
		abstractness := 0.0
		if nc > 0 {
			abstractness = float64(na) / float64(nc)
		}
		distance := math.Abs(abstractness + instability - 1.0)

		label := rp.relDir
		shortName := label
		if strings.HasPrefix(shortName, "internal/") {
			shortName = strings.TrimPrefix(shortName, "internal/")
		}

		out = append(out, pkgMetrics{
			ImportPath: impPath,
			Label:      label,
			ShortName:  shortName,
			Ca:         pCa,
			Ce:         pCe,
			I:          instability,
			Na:         na,
			Nc:         nc,
			A:          abstractness,
			D:          distance,
		})
	}

	sort.Slice(out, func(i, j int) bool {
		if math.Abs(out[i].D-out[j].D) > 1e-9 {
			return out[i].D < out[j].D
		}
		return out[i].Label < out[j].Label
	})

	return out, cycles, nil
}

func countCycles[T any](adj map[string][]string, nodes map[string]T) int {
	const (
		unvisited = 0
		visiting  = 1
		visited   = 2
	)
	color := make(map[string]int, len(nodes))
	keys := make([]string, 0, len(nodes))
	for k := range nodes {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	cycles := 0
	var dfs func(u string)
	dfs = func(u string) {
		color[u] = visiting
		for _, v := range adj[u] {
			switch color[v] {
			case unvisited:
				dfs(v)
			case visiting:
				cycles++
			}
		}
		color[u] = visited
	}

	for _, k := range keys {
		if color[k] == unvisited {
			dfs(k)
		}
	}
	return cycles
}

func statusColor(d float64, pal palette) string {
	switch {
	case d <= 0.30+1e-9:
		return pal.Good
	case d <= 0.65+1e-9:
		return pal.Warn
	default:
		return pal.Bad
	}
}

func renderSVG(metrics []pkgMetrics, avgD float64, maxCe, cycles int, pal palette) string {
	const (
		width      = 960.0
		height     = 540.0
		leftPanelX = 16.0
		leftPanelY = 76.0
		leftPanelW = 472.0
		leftPanelH = 448.0

		plotX = 72.0
		plotY = 100.0
		plotW = 360.0
		plotH = 360.0
	)

	px := func(i float64) float64 { return plotX + i*plotW }
	py := func(a float64) float64 { return plotY + plotH - a*plotH }

	clusters := clusterPoints(metrics, px, py)
	labels := placeClusterLabels(clusters, plotX, plotY, plotW, plotH, leftPanelX+leftPanelW)

	var b strings.Builder
	b.Grow(16 * 1024)

	fmt.Fprintf(&b, `<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 %.0f %.0f" width="100%%" role="img" aria-label="Gymbag D-Metrics (Distance from the Main Sequence)">`+"\n", width, height)
	fmt.Fprintf(&b, `<defs>`+"\n")
	fmt.Fprintf(&b, `  <style>`+"\n")
	fmt.Fprintf(&b, `    .title { font: 700 17px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .subtitle { font: 400 12px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Muted)
	fmt.Fprintf(&b, `    .panel-title { font: 600 12px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .tick { font: 400 10px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; fill: %s; }`+"\n", pal.Muted)
	fmt.Fprintf(&b, `    .axis-label { font: 600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .zone-pain { font: 600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; opacity: 0.85; }`+"\n", pal.PainZone)
	fmt.Fprintf(&b, `    .zone-useless { font: 600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; opacity: 0.85; }`+"\n", pal.UselessZone)
	fmt.Fprintf(&b, `    .mainseq-label { font: 600 11px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.MainSeq)
	fmt.Fprintf(&b, `    .pt-label { font: 500 10.5px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .cluster-num { font: 700 10px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; fill: #ffffff; }`+"\n")
	fmt.Fprintf(&b, `    .kpi-label { font: 500 10px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Muted)
	fmt.Fprintf(&b, `    .kpi-val { font: 700 16px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .th { font: 600 10.5px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Muted)
	fmt.Fprintf(&b, `    .td { font: 400 11px ui-monospace, SFMono-Regular, Menlo, Monaco, Consolas, monospace; fill: %s; }`+"\n", pal.Text)
	fmt.Fprintf(&b, `    .legend { font: 400 10.5px -apple-system, BlinkMacSystemFont, "Segoe UI", Helvetica, Arial, sans-serif; fill: %s; }`+"\n", pal.Muted)
	fmt.Fprintf(&b, `  </style>`+"\n")
	fmt.Fprintf(&b, `</defs>`+"\n\n")

	// Card background & header
	fmt.Fprintf(&b, `<rect x="0.5" y="0.5" width="%.0f" height="%.0f" rx="12" fill="%s" stroke="%s"/>`+"\n",
		width-1, height-1, pal.Bg, pal.Border)
	fmt.Fprintf(&b, `<path d="M12.5,0.5 H%.1f A12,12 0 0 1 %.1f,12.5 V64 H0.5 V12.5 A12,12 0 0 1 12.5,0.5 Z" fill="%s"/>`+"\n",
		width-12.5, width-0.5, pal.HeaderBg)
	fmt.Fprintf(&b, `<line x1="1" y1="64" x2="%.0f" y2="64" stroke="%s"/>`+"\n", width-1, pal.Border)
	fmt.Fprintf(&b, `<text x="24" y="29" class="title">Gymbag &#8212; D-Metrics (Distance from the Main Sequence)</text>`+"\n")
	fmt.Fprintf(&b, `<text x="24" y="49" class="subtitle">Robert C. Martin package coupling &amp; abstractness across %d intra-module Go packages</text>`+"\n", len(metrics))
	fmt.Fprintf(&b, `<rect x="812" y="19" width="124" height="26" rx="13" fill="%s" stroke="%s"/>`+"\n", pal.BadgeBg, pal.Border)
	fmt.Fprintf(&b, `<text x="874" y="36" text-anchor="middle" class="tick">Pure Go stdlib</text>`+"\n\n")

	// Left Panel: Scatter Plot
	fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="8" fill="%s" stroke="%s"/>`+"\n",
		leftPanelX, leftPanelY, leftPanelW, leftPanelH, pal.PanelBg, pal.PanelBorder)

	// Plot white/dark canvas
	fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" fill="%s"/>`+"\n",
		plotX, plotY, plotW, plotH, pal.Bg)

	// Ideal corridor band: |A + I - 1| <= 0.30
	// Vertices in (I,A): (0,1), (0.3,1), (1,0.3), (1,0), (0.7,0), (0,0.7)
	fmt.Fprintf(&b, `<polygon points="%.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f %.1f,%.1f" fill="%s" fill-opacity="0.08"/>`+"\n",
		px(0), py(1),
		px(0.3), py(1),
		px(1), py(0.3),
		px(1), py(0),
		px(0.7), py(0),
		px(0), py(0.7),
		pal.IdealBand)

	// Zone of Pain: I + A <= 0.40
	fmt.Fprintf(&b, `<polygon points="%.1f,%.1f %.1f,%.1f %.1f,%.1f" fill="%s" fill-opacity="0.08"/>`+"\n",
		px(0), py(0), px(0.40), py(0), px(0), py(0.40), pal.PainZone)

	// Zone of Uselessness: I + A >= 1.60
	fmt.Fprintf(&b, `<polygon points="%.1f,%.1f %.1f,%.1f %.1f,%.1f" fill="%s" fill-opacity="0.08"/>`+"\n",
		px(1), py(1), px(0.60), py(1), px(1), py(0.60), pal.UselessZone)

	// Grid lines & ticks at 0.2 steps
	for step := 0; step <= 5; step++ {
		val := float64(step) * 0.2
		gx := px(val)
		gy := py(val)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1"/>`+"\n",
			gx, plotY, gx, plotY+plotH, pal.Grid)
		fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1"/>`+"\n",
			plotX, gy, plotX+plotW, gy, pal.Grid)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" class="tick">%.1f</text>`+"\n",
			gx, plotY+plotH+15, val)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="tick">%.1f</text>`+"\n",
			plotX-8, gy+3.5, val)
	}

	// Plot border
	fmt.Fprintf(&b, `<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" fill="none" stroke="%s" stroke-width="1.2"/>`+"\n",
		plotX, plotY, plotW, plotH, pal.Axis)

	// Axis titles
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" class="axis-label">Instability (I = Ce / (Ca + Ce))</text>`+"\n",
		plotX+plotW/2, plotY+plotH+35)
	fmt.Fprintf(&b, `<text x="34" y="%.1f" text-anchor="middle" transform="rotate(-90 34 %.1f)" class="axis-label">Abstractness (A = Na / Nc)</text>`+"\n",
		plotY+plotH/2, plotY+plotH/2)

	// Main Sequence diagonal (0,1) -> (1,0)
	fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1.8" stroke-dasharray="6,4"/>`+"\n",
		px(0), py(1), px(1), py(0), pal.MainSeq)
	msx, msy := px(0.45)+12, py(0.55)-12
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" transform="rotate(45 %.1f %.1f)" class="mainseq-label">Main Sequence (A + I = 1)</text>`+"\n",
		msx, msy, msx, msy)

	// Zone labels
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="zone-pain">Zone of Pain</text>`+"\n",
		px(0.03), py(0.24))
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="zone-useless">Zone of Uselessness</text>`+"\n",
		px(0.97), py(0.92))

	// Leader lines & labels
	for _, lb := range labels {
		if math.Hypot(lb.LX2-lb.LX1, lb.LY2-lb.LY1) > 8 {
			fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s" stroke-width="1" stroke-opacity="0.85"/>`+"\n",
				lb.LX1, lb.LY1, lb.LX2, lb.LY2, pal.Leader)
		}
	}

	// Data point markers
	for _, cl := range clusters {
		col := statusColor(cl.D, pal)
		if len(cl.Packages) > 1 {
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="10.5" fill="%s" fill-opacity="0.22" stroke="%s" stroke-width="1.5"/>`+"\n",
				cl.PX, cl.PY, col, col)
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="7.5" fill="%s"/>`+"\n",
				cl.PX, cl.PY, col)
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="middle" class="cluster-num">%d</text>`+"\n",
				cl.PX, cl.PY+3.5, len(cl.Packages))
		} else {
			fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="5" fill="%s" stroke="%s" stroke-width="1.5"/>`+"\n",
				cl.PX, cl.PY, col, pal.Bg)
		}
	}

	// Labels rendered above markers with subtle halo background for readability
	for _, lb := range labels {
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="3" fill="%s" fill-opacity="0.9"/>`+"\n",
			lb.Box.X1, lb.Box.Y1, lb.Box.X2-lb.Box.X1, lb.Box.Y2-lb.Box.Y1, pal.LabelHalo)
		for i, line := range lb.Lines {
			ly := lb.TextY + float64(i)*13.0
			fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="%s" class="pt-label">%s</text>`+"\n",
				lb.TextX, ly, lb.Anchor, xmlEscape(line))
		}
	}

	// Legend at bottom of Left Panel
	legY := leftPanelY + leftPanelH - 13
	fmt.Fprintf(&b, `<circle cx="42" cy="%.1f" r="4" fill="%s"/><text x="50" y="%.1f" class="legend">D &#8804; 0.30 (Ideal)</text>`+"\n",
		legY-3.5, pal.Good, legY)
	fmt.Fprintf(&b, `<circle cx="164" cy="%.1f" r="4" fill="%s"/><text x="172" y="%.1f" class="legend">0.30 &lt; D &#8804; 0.65</text>`+"\n",
		legY-3.5, pal.Warn, legY)
	fmt.Fprintf(&b, `<circle cx="294" cy="%.1f" r="4" fill="%s"/><text x="302" y="%.1f" class="legend">D &gt; 0.65 (Concrete/Pain)</text>`+"\n",
		legY-3.5, pal.Bad, legY)

	// Right Panel: KPI Strip + Package Table
	const (
		rightPanelX = 500.0
		rightPanelY = 76.0
		rightPanelW = 444.0
		rightPanelH = 448.0
	)
	fmt.Fprintf(&b, "\n"+`<rect x="%.0f" y="%.0f" width="%.0f" height="%.0f" rx="8" fill="%s" stroke="%s"/>`+"\n",
		rightPanelX, rightPanelY, rightPanelW, rightPanelH, pal.PanelBg, pal.PanelBorder)

	kpis := []struct {
		label string
		val   string
		color string
	}{
		{"Packages", fmt.Sprintf("%d", len(metrics)), pal.Text},
		{"Avg D", fmt.Sprintf("%.2f", avgD), statusColor(avgD, pal)},
		{"Max Ce", fmt.Sprintf("%d", maxCe), pal.Text},
		{"Cycles", fmt.Sprintf("%d", cycles), func() string {
			if cycles == 0 {
				return pal.Good
			}
			return pal.Bad
		}()},
	}

	kpiW := 99.0
	kpiGap := 8.0
	kpiStartX := rightPanelX + 12.0
	kpiY := rightPanelY + 12.0
	for i, k := range kpis {
		kx := kpiStartX + float64(i)*(kpiW+kpiGap)
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="46" rx="6" fill="%s" stroke="%s"/>`+"\n",
			kx, kpiY, kpiW, pal.Bg, pal.PanelBorder)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="kpi-label">%s</text>`+"\n",
			kx+10, kpiY+16, xmlEscape(k.label))
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="kpi-val" style="fill: %s;">%s</text>`+"\n",
			kx+10, kpiY+36, k.color, xmlEscape(k.val))
	}

	// Table box
	tableX := rightPanelX + 12.0
	tableY := rightPanelY + 68.0
	tableW := rightPanelW - 24.0
	tableH := 338.0
	fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="6" fill="%s" stroke="%s"/>`+"\n",
		tableX, tableY, tableW, tableH, pal.Bg, pal.PanelBorder)

	// Table header
	hdrY := tableY + 17.0
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="th">Package</text>`+"\n", tableX+10, hdrY)
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="th">Ca</text>`+"\n", tableX+220, hdrY)
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="th">Ce</text>`+"\n", tableX+256, hdrY)
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="th">I</text>`+"\n", tableX+306, hdrY)
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="th">A</text>`+"\n", tableX+356, hdrY)
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="th">D</text>`+"\n", tableX+402, hdrY)
	fmt.Fprintf(&b, `<line x1="%.1f" y1="%.1f" x2="%.1f" y2="%.1f" stroke="%s"/>`+"\n",
		tableX, tableY+24, tableX+tableW, tableY+24, pal.PanelBorder)

	rowStartY := tableY + 26.0
	rowH := 19.2
	for idx, m := range metrics {
		ry := rowStartY + float64(idx)*rowH
		if idx%2 == 1 {
			fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s" fill-opacity="0.55"/>`+"\n",
				tableX+1, ry, tableW-2, rowH, pal.PanelBg)
		}
		ty := ry + 13.2
		col := statusColor(m.D, pal)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="td">%s</text>`+"\n", tableX+10, ty, xmlEscape(m.Label))
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="td">%d</text>`+"\n", tableX+220, ty, m.Ca)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="td">%d</text>`+"\n", tableX+256, ty, m.Ce)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="td">%.2f</text>`+"\n", tableX+306, ty, m.I)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="td">%.2f</text>`+"\n", tableX+356, ty, m.A)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" text-anchor="end" class="td" style="font-weight: 700; fill: %s;">%.2f</text>`+"\n", tableX+402, ty, col, m.D)
		fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="3.2" fill="%s"/>`+"\n", tableX+410, ty-3.5, col)
	}

	// Formula footer inside right panel
	fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="legend">D = |A + I &#8722; 1|  &#183;  I = Ce / (Ca + Ce)  &#183;  A = Na / Nc  &#183;  Sorted by D ascending</text>`+"\n",
		tableX+2, rightPanelY+rightPanelH-13)

	b.WriteString("</svg>\n")
	return b.String()
}

func clusterPoints(metrics []pkgMetrics, px, py func(float64) float64) []pointCluster {
	type key struct {
		x, y int
	}
	groups := make(map[key]*pointCluster)
	var keys []key
	for _, m := range metrics {
		kx := int(math.Round(m.I * 1000))
		ky := int(math.Round(m.A * 1000))
		k := key{kx, ky}
		cl, ok := groups[k]
		if !ok {
			cl = &pointCluster{
				I:  m.I,
				A:  m.A,
				D:  m.D,
				PX: px(m.I),
				PY: py(m.A),
			}
			groups[k] = cl
			keys = append(keys, k)
		}
		cl.Packages = append(cl.Packages, m)
	}

	sort.Slice(keys, func(i, j int) bool {
		if keys[i].x != keys[j].x {
			return keys[i].x < keys[j].x
		}
		return keys[i].y < keys[j].y
	})

	res := make([]pointCluster, 0, len(keys))
	for _, k := range keys {
		cl := groups[k]
		sort.Slice(cl.Packages, func(i, j int) bool {
			return cl.Packages[i].ShortName < cl.Packages[j].ShortName
		})
		res = append(res, *cl)
	}
	return res
}

func formatClusterLines(cl pointCluster) []string {
	if len(cl.Packages) == 1 {
		m := cl.Packages[0]
		if m.Label == "cmd/gymbag" {
			return []string{"cmd/gymbag"}
		}
		return []string{m.ShortName}
	}
	names := make([]string, len(cl.Packages))
	for i, p := range cl.Packages {
		names[i] = p.ShortName
	}
	var lines []string
	cur := ""
	for _, n := range names {
		if cur == "" {
			cur = n
			continue
		}
		if len(cur)+2+len(n) <= 16 {
			cur += ", " + n
		} else {
			lines = append(lines, cur+",")
			cur = n
		}
	}
	if cur != "" {
		lines = append(lines, cur)
	}
	return lines
}

func placeClusterLabels(clusters []pointCluster, plotX, plotY, plotW, plotH, panelRight float64) []placedLabel {
	// Fixed obstacles inside the plot that labels must never overlap.
	obstacles := []rect{
		// "Zone of Pain" label at (px(0.03), py(0.24))
		{plotX + 0.03*plotW - 2, plotY + plotH - 0.24*plotH - 13, plotX + 0.03*plotW + 84, plotY + plotH - 0.24*plotH + 4},
		// "Zone of Uselessness" label
		{plotX + 0.97*plotW - 122, plotY + plotH - 0.92*plotH - 13, plotX + 0.97*plotW + 2, plotY + plotH - 0.92*plotH + 4},
		// "Main Sequence (A + I = 1)" rotated label area around center
		{plotX + 0.45*plotW - 44, plotY + plotH - 0.55*plotH - 64, plotX + 0.45*plotW + 68, plotY + plotH - 0.55*plotH + 42},
	}

	pointRects := make([]rect, len(clusters))
	for i, cl := range clusters {
		r := 7.0
		if len(cl.Packages) > 1 {
			r = 12.0
		}
		pr := rect{cl.PX - r, cl.PY - r, cl.PX + r, cl.PY + r}
		pointRects[i] = pr
		obstacles = append(obstacles, pr)
	}

	// Stay cleanly inside the left panel (allowing the right margin up to panelRight-6 for I=1.00 edge).
	bounds := rect{plotX + 4, plotY + 4, panelRight - 6, plotY + plotH - 6}

	type prefOffset struct {
		dx, dy float64
		anchor string
	}
	preferredOffsets := map[string]prefOffset{
		"server":     {-12, 0, "end"},
		"store":      {12, -7, "start"},
		"waf":        {12, -6, "start"},
		"tlsmanager": {-5, -35, "end"},
		"clientip":   {4, -56, "start"},
		"localpki":   {0, -19, "middle"},
		"config":     {9, -44, "start"},
		"mcserver":   {12, -19, "start"},
		"proxy":      {-12, -19, "end"},
		"tcpguard":   {-9, -48, "end"},
		"cli":        {0, -77, "middle"},
		"cmd/gymbag": {6, -19, "middle"},
	}

	// Place elevated points first, then bottom-axis points from right to left.
	ordered := make([]pointCluster, len(clusters))
	copy(ordered, clusters)
	sort.Slice(ordered, func(i, j int) bool {
		if math.Abs(ordered[i].A-ordered[j].A) > 1e-6 {
			return ordered[i].A > ordered[j].A
		}
		return ordered[i].I > ordered[j].I
	})

	placed := make([]placedLabel, 0, len(ordered))
	radii := []float64{16, 24, 34, 46, 60, 76, 94, 114, 136, 160}
	anglesDeg := []float64{-90, -75, -105, -60, -120, -45, -135, -30, -150, -15, -165, 0, 180, 25, 155}

	makeBoxAndCheck := func(cl pointCluster, lines []string, cx, cy, boxW, boxH float64, anchor string, allowLeaderCross bool) *placedLabel {
		var box rect
		var textX float64
		switch anchor {
		case "end":
			box = rect{cx - boxW, cy - boxH/2, cx, cy + boxH/2}
			textX = cx - 4
		case "middle":
			box = rect{cx - boxW/2, cy - boxH/2, cx + boxW/2, cy + boxH/2}
			textX = cx
		default:
			anchor = "start"
			box = rect{cx, cy - boxH/2, cx + boxW, cy + boxH/2}
			textX = cx + 4
		}
		textY := box.Y1 + 12.0

		if box.X1 < bounds.X1 || box.X2 > bounds.X2 || box.Y1 < bounds.Y1 || box.Y2 > bounds.Y2 {
			return nil
		}
		padded := box.pad(3.0)
		for _, ob := range obstacles {
			if padded.intersects(ob) {
				return nil
			}
		}

		lx2 := math.Max(box.X1, math.Min(cl.PX, box.X2))
		ly2 := math.Max(box.Y1, math.Min(cl.PY, box.Y2))

		if !allowLeaderCross {
			for idxOb, ob := range obstacles {
				if idxOb >= 3 && idxOb < 3+len(clusters) {
					c := clusters[idxOb-3]
					if math.Abs(c.PX-cl.PX) < 0.5 && math.Abs(c.PY-cl.PY) < 0.5 {
						continue
					}
				}
				if segmentIntersectsRect(cl.PX, cl.PY, lx2, ly2, ob) {
					return nil
				}
			}
			for _, prev := range placed {
				if segmentsIntersect(cl.PX, cl.PY, lx2, ly2, prev.LX1, prev.LY1, prev.LX2, prev.LY2) {
					return nil
				}
			}
		}

		return &placedLabel{
			Cluster: cl,
			Lines:   lines,
			Box:     box,
			TextX:   textX,
			TextY:   textY,
			Anchor:  anchor,
			LX1:     cl.PX,
			LY1:     cl.PY,
			LX2:     lx2,
			LY2:     ly2,
		}
	}

	tryPlace := func(cl pointCluster, lines []string, boxW, boxH float64, allowLeaderCross bool) *placedLabel {
		key := cl.Packages[0].ShortName
		if cl.Packages[0].Label == "cmd/gymbag" {
			key = cl.Packages[0].Label
		}
		if pref, ok := preferredOffsets[key]; ok {
			if cand := makeBoxAndCheck(cl, lines, cl.PX+pref.dx, cl.PY+pref.dy, boxW, boxH, pref.anchor, allowLeaderCross); cand != nil {
				return cand
			}
		}

		var best *placedLabel
		bestScore := math.Inf(1)

		for _, rad := range radii {
			for _, angDeg := range anglesDeg {
				ang := angDeg * math.Pi / 180.0
				cx := cl.PX + rad*math.Cos(ang)
				cy := cl.PY + rad*math.Sin(ang)

				anchor := "start"
				if cl.I >= 0.99 && cx+boxW/2 <= bounds.X2 && cx-boxW/2 >= cl.PX-30 {
					anchor = "middle"
				} else if math.Cos(ang) < -0.25 {
					anchor = "end"
				} else if math.Abs(math.Cos(ang)) <= 0.25 {
					anchor = "middle"
				}

				cand := makeBoxAndCheck(cl, lines, cx, cy, boxW, boxH, anchor, allowLeaderCross)
				if cand == nil {
					continue
				}

				score := rad
				if cand.Box.X2 > plotX+plotW && cl.I < 0.99 {
					score += 40.0
				}
				if cl.I >= 0.99 && cand.Box.X1 < plotX+plotW-32 {
					score += 50.0
				}
				if score < bestScore {
					bestScore = score
					best = cand
				}
			}
			if best != nil && bestScore < 1000 {
				break
			}
		}
		return best
	}

	for _, cl := range ordered {
		lines := formatClusterLines(cl)
		maxChars := 0
		for _, l := range lines {
			if len(l) > maxChars {
				maxChars = len(l)
			}
		}
		boxW := float64(maxChars)*6.5 + 8.0
		boxH := float64(len(lines))*13.0 + 4.0

		best := tryPlace(cl, lines, boxW, boxH, false)
		if best == nil {
			best = tryPlace(cl, lines, boxW, boxH, true)
		}
		if best == nil {
			// Grid scan guarantee: find nearest non-overlapping spot inside bounds
			bestDist := math.Inf(1)
			for gy := bounds.Y1; gy+boxH <= bounds.Y2; gy += 12 {
				for gx := bounds.X1; gx+boxW <= bounds.X2; gx += 12 {
					box := rect{gx, gy, gx + boxW, gy + boxH}
					padded := box.pad(3.0)
					collides := false
					for _, ob := range obstacles {
						if padded.intersects(ob) {
							collides = true
							break
						}
					}
					if collides {
						continue
					}
					cx := (box.X1 + box.X2) / 2
					cy := (box.Y1 + box.Y2) / 2
					d := math.Hypot(cx-cl.PX, cy-cl.PY)
					if d < bestDist {
						bestDist = d
						best = &placedLabel{
							Cluster: cl,
							Lines:   lines,
							Box:     box,
							TextX:   box.X1 + 4,
							TextY:   box.Y1 + 12.0,
							Anchor:  "start",
							LX1:     cl.PX,
							LY1:     cl.PY,
							LX2:     cx,
							LY2:     box.Y2,
						}
					}
				}
			}
		}
		if best == nil {
			fatalf("unable to place label for cluster at (%.2f, %.2f) without overlap", cl.I, cl.A)
		}

		obstacles = append(obstacles, best.Box.pad(3.0))
		placed = append(placed, *best)
	}

	return placed
}

func segmentIntersectsRect(x1, y1, x2, y2 float64, r rect) bool {
	// Liang-Barsky line clipping for t in [0.1, 0.95] so endpoints touching own marker don't count
	dx := x2 - x1
	dy := y2 - y1
	t0, t1 := 0.10, 0.95
	clip := func(p, q float64) bool {
		if p == 0 {
			return q >= 0
		}
		t := q / p
		if p < 0 {
			if t > t1 {
				return false
			}
			if t > t0 {
				t0 = t
			}
		} else {
			if t < t0 {
				return false
			}
			if t < t1 {
				t1 = t
			}
		}
		return true
	}
	return clip(-dx, x1-r.X1) &&
		clip(dx, r.X2-x1) &&
		clip(-dy, y1-r.Y1) &&
		clip(dy, r.Y2-y1) &&
		t0 <= t1
}

func segmentsIntersect(ax, ay, bx, by, cx, cy, dx, dy float64) bool {
	if (ax == cx && ay == cy) || (bx == dx && by == dy) {
		return false
	}
	ccw := func(p1x, p1y, p2x, p2y, p3x, p3y float64) float64 {
		return (p2x-p1x)*(p3y-p1y) - (p2y-p1y)*(p3x-p1x)
	}
	d1 := ccw(cx, cy, dx, dy, ax, ay)
	d2 := ccw(cx, cy, dx, dy, bx, by)
	d3 := ccw(ax, ay, bx, by, cx, cy)
	d4 := ccw(ax, ay, bx, by, dx, dy)
	return ((d1 > 0 && d2 < 0) || (d1 < 0 && d2 > 0)) &&
		((d3 > 0 && d4 < 0) || (d3 < 0 && d4 > 0))
}

func xmlEscape(s string) string {
	var b bytes.Buffer
	for _, r := range s {
		switch r {
		case '&':
			b.WriteString("&amp;")
		case '<':
			b.WriteString("&lt;")
		case '>':
			b.WriteString("&gt;")
		case '"':
			b.WriteString("&quot;")
		case '\'':
			b.WriteString("&#39;")
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}
