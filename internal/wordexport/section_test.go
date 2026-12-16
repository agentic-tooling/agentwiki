package wordexport

import (
	"encoding/xml"
	"strings"
	"testing"
)

func TestEnsurePagePart_FirstPageFooter_AddsDefaultPageNumber(t *testing.T) {
	tests := []struct {
		name        string
		sectionAttr string
	}{
		{name: "standard section"},
		{name: "section with attributes", sectionAttr: " w:rsidR=\"1234ABCD\""},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			const firstID = "rIdAgentWikifooter"
			const firstFile = "agentwiki-footer.xml"
			document := "<w:document xmlns:w=\"" + wordNS + "\" xmlns:r=\"" + strings.TrimSuffix(officeRels, "/") +
				"\"><w:body><w:sectPr" + test.sectionAttr +
				"><w:headerReference w:type=\"first\" r:id=\"firstHeader\"/>" +
				"<w:footerReference w:type=\"first\" r:id=\"" + firstID + "\"/><w:titlePg/>" +
				"</w:sectPr></w:body></w:document>"
			pkg := wordPackage{
				documentPart: []byte(document),
				documentRels: []byte("<Relationships><Relationship Id=\"" + firstID + "\" Type=\"" + officeRels +
					"footer\" Target=\"" + firstFile + "\"/></Relationships>"),
				contentTypes: []byte("<Types></Types>"),
				"word/" + firstFile: []byte("<w:ftr xmlns:w=\"" + wordNS +
					"\"><w:p><w:r><w:t>Letterhead footer</w:t></w:r></w:p></w:ftr>"),
			}
			if err := pkg.ensurePagePart("footer", footerParagraph); err != nil {
				t.Fatal(err)
			}
			var parsed struct {
				Footers []struct {
					Type string `xml:"type,attr"`
					ID   string `xml:"id,attr"`
				} `xml:"body>sectPr>footerReference"`
			}
			if err := xml.Unmarshal(pkg[documentPart], &parsed); err != nil {
				t.Fatal(err)
			}
			if len(parsed.Footers) != 2 || parsed.Footers[0].Type != "default" ||
				parsed.Footers[1].Type != "first" || parsed.Footers[1].ID != firstID {
				t.Fatalf("expected a default footer distinct from the original first-page footer, got %+v", parsed.Footers)
			}
			if !strings.Contains(string(pkg[documentPart]), "<w:sectPr"+test.sectionAttr+">") {
				t.Fatal("section properties changed")
			}
			links, err := pkg.relationships(documentRels)
			if err != nil {
				t.Fatal(err)
			}
			if len(links) != 2 || links[1].ID != parsed.Footers[0].ID || links[1].ID == firstID {
				t.Fatalf("invalid default footer relationship: %+v", links)
			}
			hasPage, err := wordFields(pkg["word/"+links[1].Target])
			if err != nil || !hasPage {
				t.Fatalf("subsequent pages need a live PAGE field: %v", err)
			}
			if !strings.Contains(string(pkg["word/"+firstFile]), "Letterhead footer") {
				t.Fatal("first-page footer content was lost")
			}
		})
	}
}
