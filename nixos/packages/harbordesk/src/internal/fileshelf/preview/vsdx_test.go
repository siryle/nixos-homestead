package preview

import (
	"archive/zip"
	"bytes"
	"strings"
	"testing"
)

func buildTestVSDX(t *testing.T) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	add := func(name string, body []byte) {
		t.Helper()
		w, err := zw.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := w.Write(body); err != nil {
			t.Fatal(err)
		}
	}

	add("visio/pages/pages.xml", []byte(`<?xml version="1.0" encoding="utf-8"?>
<Pages xmlns="http://schemas.microsoft.com/office/visio/2012/main"
       xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <Page ID="0" Name="架构总览">
    <PageSheet>
      <Cell N="PageWidth" V="10"/>
      <Cell N="PageHeight" V="6"/>
    </PageSheet>
    <Rel r:id="rId1"/>
  </Page>
  <Page ID="1" Name="部署流程">
    <PageSheet>
      <Cell N="PageWidth" V="8"/>
      <Cell N="PageHeight" V="5"/>
    </PageSheet>
    <Rel r:id="rId2"/>
  </Page>
</Pages>`))

	add("visio/pages/_rels/pages.xml.rels", []byte(`<?xml version="1.0" encoding="utf-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rId1" Target="page1.xml"/>
  <Relationship Id="rId2" Target="page2.xml"/>
</Relationships>`))

	add("visio/masters/masters.xml", []byte(`<?xml version="1.0" encoding="utf-8"?>
<Masters xmlns="http://schemas.microsoft.com/office/visio/2012/main"
         xmlns:r="http://schemas.openxmlformats.org/officeDocument/2006/relationships">
  <Master ID="10">
    <Rel r:id="rIdM1"/>
  </Master>
</Masters>`))

	add("visio/masters/_rels/masters.xml.rels", []byte(`<?xml version="1.0" encoding="utf-8"?>
<Relationships xmlns="http://schemas.openxmlformats.org/package/2006/relationships">
  <Relationship Id="rIdM1" Target="master1.xml"/>
</Relationships>`))

	add("visio/masters/master1.xml", []byte(`<?xml version="1.0" encoding="utf-8"?>
<MasterContents xmlns="http://schemas.microsoft.com/office/visio/2012/main">
  <Shapes>
    <Shape ID="1">
      <Cell N="Width" V="2"/>
      <Cell N="Height" V="1"/>
      <Cell N="FillForegnd" V="#dbeafe"/>
      <Cell N="LineColor" V="#2563eb"/>
      <Cell N="Rounding" V="0.1"/>
    </Shape>
  </Shapes>
</MasterContents>`))

	add("visio/pages/page1.xml", []byte(`<?xml version="1.0" encoding="utf-8"?>
<PageContents xmlns="http://schemas.microsoft.com/office/visio/2012/main">
  <Shapes>
    <Shape ID="1" Master="10">
      <Cell N="PinX" V="2"/>
      <Cell N="PinY" V="4"/>
      <Text>网关服务</Text>
    </Shape>
    <Shape ID="2">
      <Cell N="BeginX" V="3"/>
      <Cell N="BeginY" V="4"/>
      <Cell N="EndX" V="6"/>
      <Cell N="EndY" V="4"/>
      <Cell N="EndArrow" V="4"/>
      <Cell N="LineColor" V="#334155"/>
    </Shape>
  </Shapes>
</PageContents>`))

	add("visio/pages/page2.xml", []byte(`<?xml version="1.0" encoding="utf-8"?>
<PageContents xmlns="http://schemas.microsoft.com/office/visio/2012/main">
  <Shapes>
    <Shape ID="5">
      <Cell N="PinX" V="4"/>
      <Cell N="PinY" V="2.5"/>
      <Cell N="Width" V="2"/>
      <Cell N="Height" V="1.5"/>
      <Cell N="FillForegnd" V="2"/>
      <Section N="Geometry">
        <Row T="Ellipse" IX="1">
          <Cell N="X" V="1"/>
          <Cell N="Y" V="0.75"/>
          <Cell N="A" V="2"/>
          <Cell N="D" V="1.5"/>
        </Row>
      </Section>
      <Text>完成节点</Text>
    </Shape>
  </Shapes>
</PageContents>`))

	// Minimal 1x1 PNG signature bytes as thumbnail test fixture.
	add("docProps/thumbnail.png", []byte{0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a})

	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestParseVSDX(t *testing.T) {
	doc, err := ParseVSDX(buildTestVSDX(t))
	if err != nil {
		t.Fatalf("ParseVSDX failed: %v", err)
	}
	if len(doc.Pages) != 2 {
		t.Fatalf("pages = %d, want 2", len(doc.Pages))
	}
	if doc.Pages[0].Name != "架构总览" || doc.Pages[1].Name != "部署流程" {
		t.Fatalf("unexpected page names: %+v", doc.Pages)
	}
	if !strings.HasPrefix(doc.ThumbnailDataURL, "data:image/png;base64,") {
		t.Fatalf("expected PNG thumbnail data URL, got %q", doc.ThumbnailDataURL)
	}
	if len(doc.Pages[0].Shapes) != 2 {
		t.Fatalf("page 1 shapes = %d, want 2", len(doc.Pages[0].Shapes))
	}
	box := doc.Pages[0].Shapes[0]
	if box.Text != "网关服务" || box.Fill != "#dbeafe" || box.Stroke != "#2563eb" {
		t.Fatalf("master inheritance mismatch: %+v", box)
	}
	conn := doc.Pages[0].Shapes[1]
	if !conn.EndArrow || len(conn.Paths) == 0 {
		t.Fatalf("connector mismatch: %+v", conn)
	}
	oval := doc.Pages[1].Shapes[0]
	if oval.Fill != "#ff0000" || !strings.Contains(oval.Paths[0].D, "A ") {
		t.Fatalf("ellipse/palette mismatch: %+v", oval)
	}
}
