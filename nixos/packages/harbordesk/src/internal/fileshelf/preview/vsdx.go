package preview

import (
	"archive/zip"
	"bytes"
	"encoding/base64"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"path"
	"sort"
	"strconv"
	"strings"
)

const (
	MaxVSDXBytes         = 32 << 20
	maxVSDXXMLBytes      = 16 << 20
	maxVSDXTotalXMLBytes = 64 << 20
	maxVSDXThumbnail     = 2 << 20
	maxVSDXPages         = 60
	maxVSDXShapesPerPage = 3000
	maxVSDXDepth         = 32
	vsdxDPI              = 96.0
)

// VSDXDocument is the JSON-friendly representation of a Visio .vsdx file
// rendered purely with Go's standard library (zero external dependencies).
type VSDXDocument struct {
	Pages            []VSDXPage `json:"pages"`
	ThumbnailDataURL string     `json:"thumbnailDataUrl,omitempty"`
	Warnings         []string   `json:"warnings,omitempty"`
}

type VSDXPage struct {
	ID     string      `json:"id"`
	Name   string      `json:"name"`
	Width  float64     `json:"width"`
	Height float64     `json:"height"`
	Shapes []VSDXShape `json:"shapes"`
}

type VSDXShape struct {
	ID         string     `json:"id"`
	Paths      []VSDXPath `json:"paths,omitempty"`
	Text       string     `json:"text,omitempty"`
	TextX      float64    `json:"textX,omitempty"`
	TextY      float64    `json:"textY,omitempty"`
	TextW      float64    `json:"textW,omitempty"`
	TextH      float64    `json:"textH,omitempty"`
	FontSize   float64    `json:"fontSize,omitempty"`
	TextColor  string     `json:"textColor,omitempty"`
	Fill       string     `json:"fill,omitempty"`
	Stroke     string     `json:"stroke,omitempty"`
	StrokeW    float64    `json:"strokeW,omitempty"`
	Dash       string     `json:"dash,omitempty"`
	BeginArrow bool       `json:"beginArrow,omitempty"`
	EndArrow   bool       `json:"endArrow,omitempty"`
	Transform  string     `json:"transform,omitempty"`
}

type VSDXPath struct {
	D      string `json:"d"`
	NoFill bool   `json:"noFill,omitempty"`
	NoLine bool   `json:"noLine,omitempty"`
}

// Standard Visio indexed palette (0..24) used when cells contain integer indices instead of #RRGGBB.
var visioPalette = map[int]string{
	0:  "#000000",
	1:  "#ffffff",
	2:  "#ff0000",
	3:  "#00ff00",
	4:  "#0000ff",
	5:  "#ffff00",
	6:  "#ff00ff",
	7:  "#00ffff",
	8:  "#800000",
	9:  "#008000",
	10: "#000080",
	11: "#808000",
	12: "#800080",
	13: "#008080",
	14: "#c0c0c0",
	15: "#e6e6e6",
	16: "#cdcdcd",
	17: "#b3b3b3",
	18: "#9a9a9a",
	19: "#808080",
	20: "#666666",
	21: "#4d4d4d",
	22: "#333333",
	23: "#1a1a1a",
	24: "#000000",
}

type vsdxRel struct {
	ID     string `xml:"Id,attr"`
	Target string `xml:"Target,attr"`
}

type vsdxRelsFile struct {
	Rels []vsdxRel `xml:"Relationship"`
}

type vsdxCell struct {
	N string `xml:"N,attr"`
	V string `xml:"V,attr"`
}

type vsdxRow struct {
	T     string     `xml:"T,attr"`
	IX    string     `xml:"IX,attr"`
	Cells []vsdxCell `xml:"Cell"`
}

type vsdxSection struct {
	N     string     `xml:"N,attr"`
	Cells []vsdxCell `xml:"Cell"`
	Rows  []vsdxRow  `xml:"Row"`
}

type vsdxShapeNode struct {
	ID       string          `xml:"ID,attr"`
	Master   string          `xml:"Master,attr"`
	Type     string          `xml:"Type,attr"`
	Cells    []vsdxCell      `xml:"Cell"`
	Sections []vsdxSection   `xml:"Section"`
	Text     vsdxTextNode    `xml:"Text"`
	Sub      []vsdxShapeNode `xml:"Shapes>Shape"`
}

type vsdxTextNode struct {
	Raw string `xml:",innerxml"`
}

type vsdxPagesXML struct {
	Pages []struct {
		ID    string     `xml:"ID,attr"`
		Name  string     `xml:"Name,attr"`
		NameU string     `xml:"NameU,attr"`
		Cells []vsdxCell `xml:"PageSheet>Cell"`
		Rel   struct {
			ID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"Rel"`
	} `xml:"Page"`
}

type vsdxMastersXML struct {
	Masters []struct {
		ID  string `xml:"ID,attr"`
		Rel struct {
			ID string `xml:"http://schemas.openxmlformats.org/officeDocument/2006/relationships id,attr"`
		} `xml:"Rel"`
	} `xml:"Master"`
}

type vsdxPageContentsXML struct {
	Shapes []vsdxShapeNode `xml:"Shapes>Shape"`
}

type vsdxMasterContentsXML struct {
	Shapes []vsdxShapeNode `xml:"Shapes>Shape"`
}

type vsdxProps struct {
	cells      map[string]string
	sections   map[string][]vsdxRow
	secCells   map[string]map[string]string
	text       string
	hasRawText bool
}

func ParseVSDX(data []byte) (*VSDXDocument, error) {
	if len(data) == 0 {
		return nil, errors.New("空文件")
	}
	if len(data) > MaxVSDXBytes {
		return nil, fmt.Errorf("VSDX 文件超过 %d MB，请下载后查看", MaxVSDXBytes/(1024*1024))
	}
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("无法读取 VSDX 压缩包: %w", err)
	}
	files := make(map[string]*zip.File, len(zr.File))
	for _, f := range zr.File {
		files[strings.ToLower(path.Clean(strings.ReplaceAll(f.Name, "\\", "/")))] = f
	}

	doc := &VSDXDocument{
		Pages: make([]VSDXPage, 0),
	}

	if thumb := extractThumbnail(files); thumb != "" {
		doc.ThumbnailDataURL = thumb
	}

	var xmlUsed int64
	readXML := func(cleanPath string) ([]byte, bool) {
		remaining := maxVSDXTotalXMLBytes - xmlUsed
		if remaining <= 0 {
			return nil, false
		}
		limit := int64(maxVSDXXMLBytes)
		if remaining < limit {
			limit = remaining
		}
		raw, ok := readZipEntry(files, cleanPath, limit)
		if !ok {
			return nil, false
		}
		xmlUsed += int64(len(raw))
		return raw, true
	}

	masters := loadMasters(readXML)
	pageRels := loadRels(readXML, "visio/pages/_rels/pages.xml.rels")

	pagesRaw, ok := readXML("visio/pages/pages.xml")
	if !ok {
		if doc.ThumbnailDataURL != "" {
			doc.Warnings = append(doc.Warnings, "未找到矢量页面定义，已显示内嵌缩略图")
			return doc, nil
		}
		return nil, errors.New("无效的 VSDX 文件：缺少 visio/pages/pages.xml")
	}

	var pagesIndex vsdxPagesXML
	if err := xml.Unmarshal(pagesRaw, &pagesIndex); err != nil {
		return nil, fmt.Errorf("解析页面索引失败: %w", err)
	}

	for i, p := range pagesIndex.Pages {
		if i >= maxVSDXPages {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("页面数量超过 %d，已截断显示", maxVSDXPages))
			break
		}
		name := strings.TrimSpace(p.Name)
		if name == "" {
			name = strings.TrimSpace(p.NameU)
		}
		if name == "" {
			name = fmt.Sprintf("页面 %d", i+1)
		}

		cellMap := cellsToMap(p.Cells)
		widthIn := parseFloat(cellMap["PageWidth"], 11.0)
		heightIn := parseFloat(cellMap["PageHeight"], 8.5)
		if widthIn <= 0 {
			widthIn = 11.0
		}
		if heightIn <= 0 {
			heightIn = 8.5
		}

		target := pageRels[p.Rel.ID]
		if target == "" {
			continue
		}
		pagePath := resolveZipTarget("visio/pages", target)
		if xmlUsed >= maxVSDXTotalXMLBytes {
			doc.Warnings = append(doc.Warnings, "VSDX 解压内容超过总大小上限，已截断剩余页面")
			break
		}
		pageRaw, ok := readXML(pagePath)
		if !ok {
			continue
		}
		var pageContent vsdxPageContentsXML
		if err := xml.Unmarshal(pageRaw, &pageContent); err != nil {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("页面 %q 解析失败", name))
			continue
		}

		pageW := round2(widthIn * vsdxDPI)
		pageH := round2(heightIn * vsdxDPI)
		shapes := make([]VSDXShape, 0, len(pageContent.Shapes))
		truncated := false
		for _, node := range pageContent.Shapes {
			collectShapes(node, masters, heightIn, 0, 0, 0, 1, 1, 0, &shapes, &truncated)
		}
		if truncated {
			doc.Warnings = append(doc.Warnings, fmt.Sprintf("页面 %q 图形超过 %d 个或嵌套层级超过 %d，已截断", name, maxVSDXShapesPerPage, maxVSDXDepth))
		}
		doc.Pages = append(doc.Pages, VSDXPage{
			ID:     p.ID,
			Name:   name,
			Width:  pageW,
			Height: pageH,
			Shapes: shapes,
		})
	}

	if len(doc.Pages) == 0 && doc.ThumbnailDataURL == "" {
		return nil, errors.New("未在 VSDX 中解析到可预览页面")
	}
	return doc, nil
}

func readZipEntry(files map[string]*zip.File, cleanPath string, limit int64) ([]byte, bool) {
	f, ok := files[strings.ToLower(path.Clean(cleanPath))]
	if !ok {
		return nil, false
	}
	rc, err := f.Open()
	if err != nil {
		return nil, false
	}
	defer rc.Close()
	raw, err := io.ReadAll(io.LimitReader(rc, limit+1))
	if err != nil || int64(len(raw)) > limit {
		return nil, false
	}
	return raw, true
}

func extractThumbnail(files map[string]*zip.File) string {
	candidates := []struct {
		path string
		mime string
	}{
		{"docprops/thumbnail.png", "image/png"},
		{"docprops/thumbnail.jpeg", "image/jpeg"},
		{"docprops/thumbnail.jpg", "image/jpeg"},
	}
	for _, c := range candidates {
		raw, ok := readZipEntry(files, c.path, maxVSDXThumbnail)
		if ok && len(raw) > 0 {
			return "data:" + c.mime + ";base64," + base64.StdEncoding.EncodeToString(raw)
		}
	}
	return ""
}

func loadRels(readXML func(string) ([]byte, bool), relsPath string) map[string]string {
	out := make(map[string]string)
	raw, ok := readXML(relsPath)
	if !ok {
		return out
	}
	var parsed vsdxRelsFile
	if err := xml.Unmarshal(raw, &parsed); err != nil {
		return out
	}
	for _, r := range parsed.Rels {
		if r.ID != "" && r.Target != "" {
			out[r.ID] = r.Target
		}
	}
	return out
}

func resolveZipTarget(baseDir, target string) string {
	target = strings.ReplaceAll(strings.TrimSpace(target), "\\", "/")
	if strings.HasPrefix(target, "/") {
		return strings.TrimPrefix(path.Clean(target), "/")
	}
	return strings.TrimPrefix(path.Clean(path.Join(baseDir, target)), "/")
}

func loadMasters(readXML func(string) ([]byte, bool)) map[string]vsdxShapeNode {
	out := make(map[string]vsdxShapeNode)
	rels := loadRels(readXML, "visio/masters/_rels/masters.xml.rels")
	raw, ok := readXML("visio/masters/masters.xml")
	if !ok {
		return out
	}
	var idx vsdxMastersXML
	if err := xml.Unmarshal(raw, &idx); err != nil {
		return out
	}
	for _, m := range idx.Masters {
		target := rels[m.Rel.ID]
		if target == "" {
			continue
		}
		masterPath := resolveZipTarget("visio/masters", target)
		mRaw, ok := readXML(masterPath)
		if !ok {
			continue
		}
		var content vsdxMasterContentsXML
		if err := xml.Unmarshal(mRaw, &content); err != nil || len(content.Shapes) == 0 {
			continue
		}
		out[m.ID] = content.Shapes[0]
	}
	return out
}

func collectShapes(
	node vsdxShapeNode,
	masters map[string]vsdxShapeNode,
	pageHeightIn float64,
	originX, originY, parentAngle float64,
	scaleX, scaleY float64,
	depth int,
	out *[]VSDXShape,
	truncated *bool,
) {
	if depth > maxVSDXDepth || len(*out) >= maxVSDXShapesPerPage {
		*truncated = true
		return
	}

	var masterProps *vsdxProps
	if node.Master != "" {
		if mNode, ok := masters[node.Master]; ok {
			mp := extractProps(mNode)
			masterProps = &mp
		}
	}
	own := extractProps(node)
	props := mergeProps(masterProps, own)

	w := parseFloat(props.cells["Width"], 0) * scaleX
	h := parseFloat(props.cells["Height"], 0) * scaleY
	pinX := parseFloat(props.cells["PinX"], 0) * scaleX
	pinY := parseFloat(props.cells["PinY"], 0) * scaleY
	locPinX := parseFloat(props.cells["LocPinX"], w/2)
	locPinY := parseFloat(props.cells["LocPinY"], h/2)
	if _, ok := props.cells["LocPinX"]; !ok {
		locPinX = w / 2
	}
	if _, ok := props.cells["LocPinY"]; !ok {
		locPinY = h / 2
	}
	angle := parseFloat(props.cells["Angle"], 0) + parentAngle

	// Check connector (BeginX/BeginY/EndX/EndY)
	beginX, hasBX := parseOptFloat(props.cells["BeginX"])
	beginY, hasBY := parseOptFloat(props.cells["BeginY"])
	endX, hasEX := parseOptFloat(props.cells["EndX"])
	endY, hasEY := parseOptFloat(props.cells["EndY"])
	isConnector := hasBX && hasBY && hasEX && hasEY

	// Compute world-space top-left origin in inches (Visio Y-up).
	worldX := originX + (pinX - locPinX)
	worldY := originY + (pinY - locPinY)

	stroke := resolveColor(props.cells["LineColor"], "#334155")
	fill := resolveColor(props.cells["FillForegnd"], "#ffffff")
	if props.cells["FillPattern"] == "0" {
		fill = "none"
	}
	if props.cells["LinePattern"] == "0" {
		stroke = "none"
	}
	strokeW := parseFloat(props.cells["LineWeight"], 0.01) * vsdxDPI
	if strokeW < 0.75 && stroke != "none" {
		strokeW = 0.75
	}
	if strokeW > 12 {
		strokeW = 12
	}
	dash := lineDash(props.cells["LinePattern"])
	beginArrow := parseInt(props.cells["BeginArrow"]) > 0
	endArrow := parseInt(props.cells["EndArrow"]) > 0

	shape := VSDXShape{
		ID:         node.ID,
		Fill:       fill,
		Stroke:     stroke,
		StrokeW:    round2(strokeW),
		Dash:       dash,
		BeginArrow: beginArrow,
		EndArrow:   endArrow,
	}

	if isConnector {
		x1 := (originX + beginX) * vsdxDPI
		y1 := (pageHeightIn - (originY + beginY)) * vsdxDPI
		x2 := (originX + endX) * vsdxDPI
		y2 := (pageHeightIn - (originY + endY)) * vsdxDPI
		// Prefer explicit geometry paths if present, otherwise straight segment.
		paths := buildGeometryPaths(props, w, h, worldX, worldY, pageHeightIn, true)
		if len(paths) == 0 {
			paths = []VSDXPath{{
				D:      fmt.Sprintf("M %.2f %.2f L %.2f %.2f", x1, y1, x2, y2),
				NoFill: true,
			}}
		}
		shape.Paths = paths
		shape.Fill = "none"
		if props.text != "" {
			shape.Text = props.text
			shape.TextX = round2((x1 + x2) / 2)
			shape.TextY = round2((y1 + y2) / 2)
			shape.TextW = math.Max(40, math.Abs(x2-x1))
			shape.TextH = math.Max(20, math.Abs(y2-y1))
		}
	} else if w > 0 && h > 0 {
		paths := buildGeometryPaths(props, w, h, worldX, worldY, pageHeightIn, false)
		if len(paths) == 0 && (shape.Fill != "none" || shape.Stroke != "none" || props.text != "") {
			x := worldX * vsdxDPI
			y := (pageHeightIn - (worldY + h)) * vsdxDPI
			sw := w * vsdxDPI
			sh := h * vsdxDPI
			rx := parseFloat(props.cells["Rounding"], 0) * vsdxDPI
			if rx > 0 {
				if rx > math.Min(sw, sh)/2 {
					rx = math.Min(sw, sh) / 2
				}
				paths = []VSDXPath{{
					D: roundedRectPath(x, y, sw, sh, rx),
				}}
			} else {
				paths = []VSDXPath{{
					D: fmt.Sprintf("M %.2f %.2f L %.2f %.2f L %.2f %.2f L %.2f %.2f Z",
						x, y, x+sw, y, x+sw, y+sh, x, y+sh),
				}}
			}
		}
		shape.Paths = paths

		if math.Abs(angle) > 0.0005 {
			cx := (originX + pinX) * vsdxDPI
			cy := (pageHeightIn - (originY + pinY)) * vsdxDPI
			deg := -angle * 180 / math.Pi
			shape.Transform = fmt.Sprintf("rotate(%.2f %.2f %.2f)", deg, cx, cy)
		}

		if props.text != "" {
			shape.Text = props.text
			shape.TextX = round2((worldX + w/2) * vsdxDPI)
			shape.TextY = round2((pageHeightIn - (worldY + h/2)) * vsdxDPI)
			shape.TextW = round2(w * vsdxDPI)
			shape.TextH = round2(h * vsdxDPI)
		}
	}

	if props.text != "" {
		fontSize := parseFloat(props.secCells["Character"]["Size"], 0) * vsdxDPI
		if fontSize <= 0 {
			fontSize = 12
		}
		if fontSize < 7 {
			fontSize = 7
		}
		if fontSize > 48 {
			fontSize = 48
		}
		shape.FontSize = round2(fontSize)
		shape.TextColor = resolveColor(props.secCells["Character"]["Color"], "#1e293b")
	}

	if len(shape.Paths) > 0 || shape.Text != "" {
		*out = append(*out, shape)
	}

	// Recursively collect grouped sub-shapes.
	if len(node.Sub) > 0 {
		sx, sy := 1.0, 1.0
		if masterProps != nil {
			mw := parseFloat(masterProps.cells["Width"], 0)
			mh := parseFloat(masterProps.cells["Height"], 0)
			if mw > 0 && w > 0 {
				sx = w / mw
			}
			if mh > 0 && h > 0 {
				sy = h / mh
			}
		}
		for _, sub := range node.Sub {
			collectShapes(sub, masters, pageHeightIn, worldX, worldY, angle, sx, sy, depth+1, out, truncated)
		}
	}
}

func buildGeometryPaths(
	props vsdxProps,
	w, h, worldX, worldY, pageHeightIn float64,
	isConnector bool,
) []VSDXPath {
	keys := make([]string, 0)
	for k := range props.sections {
		if k == "Geometry" || strings.HasPrefix(k, "Geometry") {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)

	var out []VSDXPath
	toSVG := func(lx, ly float64) (float64, float64) {
		return (worldX + lx) * vsdxDPI, (pageHeightIn - (worldY + ly)) * vsdxDPI
	}

	for _, secKey := range keys {
		rows := props.sections[secKey]
		if len(rows) == 0 {
			continue
		}
		secMeta := props.secCells[secKey]
		noFill := secMeta["NoFill"] == "1" || isConnector
		noLine := secMeta["NoLine"] == "1"
		if secMeta["NoShow"] == "1" {
			continue
		}

		var d strings.Builder
		var curX, curY float64
		hasStart := false

		for _, row := range rows {
			c := cellsToMap(row.Cells)
			switch row.T {
			case "MoveTo":
				x := parseFloat(c["X"], 0)
				y := parseFloat(c["Y"], 0)
				sx, sy := toSVG(x, y)
				fmt.Fprintf(&d, "M %.2f %.2f ", sx, sy)
				curX, curY = x, y
				hasStart = true
			case "RelMoveTo":
				x := parseFloat(c["X"], 0) * w
				y := parseFloat(c["Y"], 0) * h
				sx, sy := toSVG(x, y)
				fmt.Fprintf(&d, "M %.2f %.2f ", sx, sy)
				curX, curY = x, y
				hasStart = true
			case "LineTo":
				x := parseFloat(c["X"], curX)
				y := parseFloat(c["Y"], curY)
				sx, sy := toSVG(x, y)
				if !hasStart {
					fmt.Fprintf(&d, "M %.2f %.2f ", sx, sy)
					hasStart = true
				} else {
					fmt.Fprintf(&d, "L %.2f %.2f ", sx, sy)
				}
				curX, curY = x, y
			case "RelLineTo":
				x := parseFloat(c["X"], 0) * w
				y := parseFloat(c["Y"], 0) * h
				sx, sy := toSVG(x, y)
				if !hasStart {
					fmt.Fprintf(&d, "M %.2f %.2f ", sx, sy)
					hasStart = true
				} else {
					fmt.Fprintf(&d, "L %.2f %.2f ", sx, sy)
				}
				curX, curY = x, y
			case "RelCubBezTo":
				x := parseFloat(c["X"], 0) * w
				y := parseFloat(c["Y"], 0) * h
				x1 := parseFloat(c["A"], 0) * w
				y1 := parseFloat(c["B"], 0) * h
				x2 := parseFloat(c["C"], 0) * w
				y2 := parseFloat(c["D"], 0) * h
				sx1, sy1 := toSVG(x1, y1)
				sx2, sy2 := toSVG(x2, y2)
				sx, sy := toSVG(x, y)
				fmt.Fprintf(&d, "C %.2f %.2f %.2f %.2f %.2f %.2f ", sx1, sy1, sx2, sy2, sx, sy)
				curX, curY = x, y
			case "ArcTo":
				x := parseFloat(c["X"], curX)
				y := parseFloat(c["Y"], curY)
				a := parseFloat(c["A"], 0)
				sx, sy := toSVG(x, y)
				if math.Abs(a) < 1e-4 {
					fmt.Fprintf(&d, "L %.2f %.2f ", sx, sy)
				} else {
					chord := math.Hypot(x-curX, y-curY)
					if chord > 1e-5 {
						r := math.Abs((chord*chord)/(8*a) + a/2)
						largeArc := 0
						if math.Abs(a) > chord/2 {
							largeArc = 1
						}
						sweep := 1
						if a < 0 {
							sweep = 0
						}
						fmt.Fprintf(&d, "A %.2f %.2f 0 %d %d %.2f %.2f ",
							r*vsdxDPI, r*vsdxDPI, largeArc, sweep, sx, sy)
					}
				}
				curX, curY = x, y
			case "EllipticalArcTo":
				x := parseFloat(c["X"], curX)
				y := parseFloat(c["Y"], curY)
				sx, sy := toSVG(x, y)
				// Approximate elliptical arc cleanly as smooth line when exact ratios absent.
				fmt.Fprintf(&d, "L %.2f %.2f ", sx, sy)
				curX, curY = x, y
			case "Ellipse":
				cx := parseFloat(c["X"], w/2)
				cy := parseFloat(c["Y"], h/2)
				rx := math.Abs(parseFloat(c["A"], w) - cx)
				ry := math.Abs(parseFloat(c["D"], h) - cy)
				if rx <= 0 {
					rx = w / 2
				}
				if ry <= 0 {
					ry = h / 2
				}
				scx, scy := toSVG(cx, cy)
				srx, sry := rx*vsdxDPI, ry*vsdxDPI
				fmt.Fprintf(&d, "M %.2f %.2f A %.2f %.2f 0 1 0 %.2f %.2f A %.2f %.2f 0 1 0 %.2f %.2f Z ",
					scx-srx, scy, srx, sry, scx+srx, scy, srx, sry, scx-srx, scy)
				hasStart = true
			}
		}

		pathStr := strings.TrimSpace(d.String())
		if pathStr != "" {
			out = append(out, VSDXPath{
				D:      pathStr,
				NoFill: noFill,
				NoLine: noLine,
			})
		}
	}
	return out
}

func extractProps(node vsdxShapeNode) vsdxProps {
	p := vsdxProps{
		cells:    cellsToMap(node.Cells),
		sections: make(map[string][]vsdxRow),
		secCells: make(map[string]map[string]string),
	}
	for _, sec := range node.Sections {
		if len(sec.Rows) > 0 {
			p.sections[sec.N] = sec.Rows
			if sec.N == "Character" {
				p.secCells["Character"] = cellsToMap(sec.Rows[0].Cells)
			}
		}
		if len(sec.Cells) > 0 {
			if p.secCells[sec.N] == nil {
				p.secCells[sec.N] = make(map[string]string)
			}
			for _, c := range sec.Cells {
				p.secCells[sec.N][c.N] = c.V
			}
		}
	}
	txt := stripVSDXText(node.Text.Raw)
	if txt != "" {
		p.text = txt
		p.hasRawText = true
	}
	return p
}

func mergeProps(base *vsdxProps, own vsdxProps) vsdxProps {
	if base == nil {
		return own
	}
	out := vsdxProps{
		cells:    make(map[string]string, len(base.cells)+len(own.cells)),
		sections: make(map[string][]vsdxRow, len(base.sections)+len(own.sections)),
		secCells: make(map[string]map[string]string, len(base.secCells)+len(own.secCells)),
		text:     base.text,
	}
	for k, v := range base.cells {
		out.cells[k] = v
	}
	for k, v := range own.cells {
		if v != "" {
			out.cells[k] = v
		}
	}
	for k, v := range base.sections {
		out.sections[k] = v
	}
	for k, v := range own.sections {
		out.sections[k] = v
	}
	for k, m := range base.secCells {
		cp := make(map[string]string, len(m))
		for mk, mv := range m {
			cp[mk] = mv
		}
		out.secCells[k] = cp
	}
	for k, m := range own.secCells {
		if out.secCells[k] == nil {
			out.secCells[k] = make(map[string]string, len(m))
		}
		for mk, mv := range m {
			if mv != "" {
				out.secCells[k][mk] = mv
			}
		}
	}
	if own.hasRawText {
		out.text = own.text
	}
	return out
}

func stripVSDXText(raw string) string {
	if strings.TrimSpace(raw) == "" {
		return ""
	}
	dec := xml.NewDecoder(strings.NewReader("<r>" + raw + "</r>"))
	var b strings.Builder
	for {
		tok, err := dec.Token()
		if err != nil {
			break
		}
		switch t := tok.(type) {
		case xml.CharData:
			b.Write(t)
		case xml.StartElement:
			if t.Name.Local == "pp" || t.Name.Local == "tp" || t.Name.Local == "br" {
				if b.Len() > 0 && !strings.HasSuffix(b.String(), "\n") {
					b.WriteByte('\n')
				}
			}
		}
	}
	return strings.TrimSpace(b.String())
}

func cellsToMap(cells []vsdxCell) map[string]string {
	m := make(map[string]string, len(cells))
	for _, c := range cells {
		if c.N != "" {
			m[c.N] = strings.TrimSpace(c.V)
		}
	}
	return m
}

func parseFloat(s string, fallback float64) float64 {
	v, ok := parseOptFloat(s)
	if !ok {
		return fallback
	}
	return v
}

func parseOptFloat(s string) (float64, bool) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(s, 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, false
	}
	return v, true
}

func parseInt(s string) int {
	v, _ := strconv.Atoi(strings.TrimSpace(s))
	return v
}

func resolveColor(raw, fallback string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return fallback
	}
	if strings.HasPrefix(raw, "#") && (len(raw) == 7 || len(raw) == 4) && isHex(raw[1:]) {
		return raw
	}
	if idx, err := strconv.Atoi(raw); err == nil {
		if c, ok := visioPalette[idx]; ok {
			return c
		}
	}
	if len(raw) == 6 && isHex(raw) {
		return "#" + raw
	}
	return fallback
}

func isHex(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) {
			return false
		}
	}
	return true
}

func lineDash(pattern string) string {
	switch parseInt(pattern) {
	case 2:
		return "6 4"
	case 3:
		return "2 3"
	case 4:
		return "8 3 2 3"
	case 5:
		return "8 3 2 3 2 3"
	default:
		return ""
	}
}

func roundedRectPath(x, y, w, h, r float64) string {
	return fmt.Sprintf(
		"M %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f L %.2f %.2f Q %.2f %.2f %.2f %.2f Z",
		x+r, y,
		x+w-r, y,
		x+w, y, x+w, y+r,
		x+w, y+h-r,
		x+w, y+h, x+w-r, y+h,
		x+r, y+h,
		x, y+h, x, y+h-r,
		x, y+r,
		x, y, x+r, y,
	)
}

func round2(v float64) float64 {
	return math.Round(v*100) / 100
}
