package wordexport

import (
	"archive/zip"
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

const (
	documentPart     = "word/document.xml"
	documentRels     = "word/_rels/document.xml.rels"
	contentTypes     = "[Content_Types].xml"
	stylesPart       = "word/styles.xml"
	wordNS           = "http://schemas.openxmlformats.org/wordprocessingml/2006/main"
	officeRels       = "http://schemas.openxmlformats.org/officeDocument/2006/relationships/"
	wordPartType     = "application/vnd.openxmlformats-officedocument.wordprocessingml."
	pageField        = `<w:fldSimple w:instr=" PAGE "><w:r><w:t>1</w:t></w:r></w:fldSimple>`
	footerParagraph  = `<w:p xmlns:w="` + wordNS + `"><w:pPr><w:jc w:val="right"/></w:pPr>` + pageField + `</w:p>`
	headerParagraph  = `<w:p><w:pPr><w:pBdr><w:bottom w:val="single" w:sz="4" w:space="4" w:color="CCD6DF"/></w:pBdr></w:pPr><w:r><w:rPr><w:b/><w:color w:val="405B70"/><w:sz w:val="18"/></w:rPr><w:t>Project review</w:t></w:r></w:p>`
	defaultTableHead = `<w:tblStylePr w:type="firstRow"><w:rPr><w:b/><w:color w:val="183849"/></w:rPr><w:tcPr><w:shd w:val="clear" w:color="auto" w:fill="E5F0F5"/><w:vAlign w:val="center"/></w:tcPr></w:tblStylePr>`
)

type wordPackage map[string][]byte

type relationship struct {
	Type       string `xml:"Type,attr"`
	ID         string `xml:"Id,attr"`
	Target     string `xml:"Target,attr"`
	TargetMode string `xml:"TargetMode,attr"`
}

func stageReference(workDir, filePath, outputPath string) (string, error) {
	if filePath == "" {
		return "", nil
	}
	root, err := os.OpenRoot(filepath.Dir(filePath))
	if err != nil {
		return "", fmt.Errorf("open reference DOCX directory: %w", err)
	}
	defer func() { _ = root.Close() }()
	referenceInfo, err := root.Stat(filepath.Base(filePath))
	if err != nil {
		return "", fmt.Errorf("locate reference DOCX: %w", err)
	}
	if outputInfo, err := os.Stat(outputPath); err == nil && os.SameFile(referenceInfo, outputInfo) {
		return "", errors.New("reference DOCX and output must be different files")
	}
	content, err := readFile(root, filepath.Base(filePath), maxDOCX)
	if err != nil {
		return "", fmt.Errorf("read reference DOCX: %w", err)
	}
	pkg, err := openPackage(content)
	if err != nil {
		return "", fmt.Errorf("validate reference DOCX: %w", err)
	}
	if err := pkg.checkResources(); err != nil {
		return "", fmt.Errorf("validate reference DOCX: %w", err)
	}
	staged := filepath.Join(workDir, "reference.docx")
	if err := os.WriteFile(staged, content, 0o600); err != nil {
		return "", fmt.Errorf("stage reference DOCX: %w", err)
	}
	return staged, nil
}

func openPackage(data []byte) (wordPackage, error) {
	if len(data) > maxDOCX {
		return nil, errors.New("DOCX file exceeds the size limit")
	}
	reader, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		return nil, fmt.Errorf("read DOCX ZIP: %w", err)
	}
	pkg := make(wordPackage, len(reader.File))
	var total uint64
	for _, member := range reader.File {
		if member.FileInfo().IsDir() {
			continue
		}
		if !member.Mode().IsRegular() || !validPartName(member.Name) || pkg[member.Name] != nil {
			return nil, fmt.Errorf("invalid or duplicate DOCX part %q", member.Name)
		}
		if member.UncompressedSize64 > maxDOCX-total {
			return nil, errors.New("uncompressed DOCX exceeds the size limit")
		}
		payload, err := readPart(member)
		if err != nil {
			return nil, fmt.Errorf("read DOCX part %q: %w", member.Name, err)
		}
		pkg[member.Name] = payload
		total += member.UncompressedSize64
	}
	for _, part := range []string{documentPart, documentRels, contentTypes, stylesPart} {
		if len(pkg[part]) == 0 {
			return nil, fmt.Errorf("missing DOCX part %s", part)
		}
	}
	return pkg, nil
}

func readPart(member *zip.File) ([]byte, error) {
	file, err := member.Open()
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()
	return io.ReadAll(file)
}

func validPartName(name string) bool {
	return name != "." && name != ".." && name == path.Clean(name) &&
		!strings.HasPrefix(name, "../") && !strings.HasPrefix(name, "/") &&
		!strings.ContainsAny(name, "\\:")
}

func (pkg wordPackage) relationships(name string) ([]relationship, error) {
	var data struct {
		XMLName       xml.Name       `xml:"Relationships"`
		Relationships []relationship `xml:"Relationship"`
	}
	if err := xml.Unmarshal(pkg[name], &data); err != nil {
		return nil, fmt.Errorf("read DOCX relationships in %s: %w", name, err)
	}
	return data.Relationships, nil
}

func (pkg wordPackage) checkResources() error {
	for _, name := range slices.Sorted(maps.Keys(pkg)) {
		if strings.HasSuffix(name, ".rels") {
			links, err := pkg.relationships(name)
			if err != nil {
				return err
			}
			for _, link := range links {
				if err := checkRelationship(name, link); err != nil {
					return err
				}
			}
		}
		if strings.HasPrefix(name, "word/") && strings.HasSuffix(name, ".xml") {
			if _, err := wordFields(pkg[name]); err != nil {
				return fmt.Errorf("check Word fields in %s: %w", name, err)
			}
		}
	}
	return nil
}

func checkRelationship(part string, link relationship) error {
	target, err := url.Parse(link.Target)
	if err != nil || link.Target == "" || strings.ContainsAny(link.Target, "\\") {
		return fmt.Errorf("invalid relationship target in %s", part)
	}
	if link.TargetMode == "External" && link.Type == officeRels+"hyperlink" && webLink(target) {
		return nil
	}
	if link.TargetMode != "" && link.TargetMode != "Internal" || target.Scheme != "" ||
		target.Host != "" || strings.HasPrefix(target.Path, "//") {
		return fmt.Errorf("external resource or unsupported hyperlink in %s", part)
	}
	_, err = partTarget(part, target.Path)
	return err
}

func partTarget(relationshipsPart, target string) (string, error) {
	base := path.Dir(path.Dir(relationshipsPart))
	if strings.HasPrefix(target, "/") {
		base = "."
	}
	name := path.Join(base, strings.TrimPrefix(target, "/"))
	if !validPartName(name) {
		return "", fmt.Errorf("relationship target escapes DOCX package in %s", relationshipsPart)
	}
	return name, nil
}

func finishDocument(data []byte, diagrams []*diagram, useDefaultStyles bool) ([]byte, error) {
	pkg, err := openPackage(data)
	if err != nil {
		return nil, err
	}
	if err := pkg.checkResources(); err != nil {
		return nil, err
	}
	if err := pkg.verifyImages(diagrams); err != nil {
		return nil, err
	}
	for _, asset := range diagrams {
		pkg[documentPart] = bytes.ReplaceAll(pkg[documentPart], []byte(asset.imageURI()), []byte("diagrams/"+asset.id+".png"))
	}
	if err := pkg.cacheContents(); err != nil {
		return nil, err
	}
	for _, setting := range []struct {
		part string
		body string
	}{
		{"header", headerParagraph},
		{"footer", footerParagraph},
	} {
		if err := pkg.ensurePagePart(setting.part, setting.body); err != nil {
			return nil, err
		}
	}
	if useDefaultStyles {
		pkg.styleTableHeaders()
	}
	if err := pkg.disableAutomaticFieldUpdates(); err != nil {
		return nil, err
	}
	return pkg.archive()
}

func (pkg wordPackage) verifyImages(diagrams []*diagram) error {
	links, err := pkg.relationships(documentRels)
	if err != nil {
		return err
	}
	for _, asset := range diagrams {
		found := false
		for _, link := range links {
			if link.Type != officeRels+"image" {
				continue
			}
			target, err := partTarget(documentRels, link.Target)
			if err != nil {
				return err
			}
			if bytes.Equal(pkg[target], asset.image) &&
				bytes.Contains(pkg[documentPart], []byte(`r:embed="`+link.ID+`"`)) {
				found = true
				break
			}
		}
		if !found {
			return fmt.Errorf("exported Word document does not embed the approved %s PNG", asset.id)
		}
	}
	return nil
}

func (pkg wordPackage) ensurePagePart(kind, body string) error {
	document := pkg[documentPart]
	section, err := readPageSection(document)
	if err != nil {
		return err
	}
	links, err := pkg.relationships(documentRels)
	if err != nil {
		return err
	}
	hasDefault := false
	for _, reference := range section.references {
		if reference.kind != kind {
			continue
		}
		index := slices.IndexFunc(links, func(link relationship) bool {
			return link.ID == reference.id && link.Type == officeRels+kind
		})
		if index < 0 {
			return fmt.Errorf("missing Word %s relationship %q", kind, reference.id)
		}
		hasDefault = hasDefault || reference.variant == "default"
		if kind == "footer" {
			target, err := partTarget(documentRels, links[index].Target)
			if err != nil {
				return err
			}
			if err := pkg.ensurePageField(target); err != nil {
				return err
			}
		}
	}
	if hasDefault {
		return nil
	}

	root := "hdr"
	if kind == "footer" {
		root = "ftr"
	}
	var name, part, id string
	for suffix := ""; ; {
		name = "agentwiki-" + kind + suffix + ".xml"
		part = "word/" + name
		id = "rIdAgentWiki" + kind + suffix
		_, exists := pkg[part]
		if !exists && !slices.ContainsFunc(links, func(link relationship) bool { return link.ID == id }) {
			break
		}
		suffix += "x"
	}
	pkg[part] = []byte(`<w:` + root + ` xmlns:w="` + wordNS + `">` + body + `</w:` + root + `>`)
	reference := `<w:` + kind + `Reference w:type="default" r:id="` + id + `"/>`
	// Section properties require header references to precede footer references.
	offset := section.startTagEnd
	if kind == "footer" {
		offset = section.afterHeaders
	}
	if section.selfClosing {
		pkg[documentPart] = bytes.Join([][]byte{
			document[:offset-2], []byte(">" + reference + "</w:sectPr>"), document[offset:],
		}, nil)
	} else {
		pkg[documentPart] = bytes.Join([][]byte{document[:offset], []byte(reference), document[offset:]}, nil)
	}
	relation := `<Relationship Type="` + officeRels + kind + `" Id="` + id + `" Target="` + name + `"/>`
	override := `<Override PartName="/` + part + `" ContentType="` + wordPartType + kind + `+xml"/>`
	pkg[documentRels] = bytes.Replace(pkg[documentRels], []byte("</Relationships>"), []byte(relation+"</Relationships>"), 1)
	pkg[contentTypes] = bytes.Replace(pkg[contentTypes], []byte("</Types>"), []byte(override+"</Types>"), 1)
	return nil
}

func (pkg wordPackage) styleTableHeaders() {
	styles := string(pkg[stylesPart])
	table := strings.Index(styles, `w:styleId="Table"`)
	if table < 0 {
		return
	}
	end := strings.Index(styles[table:], "</w:style>")
	if end < 0 {
		return
	}
	style := styles[table : table+end]
	start := strings.Index(style, `<w:tblStylePr w:type="firstRow">`)
	stop := strings.Index(style, "</w:tblStylePr>")
	if start < 0 || stop < start {
		return
	}
	pkg[stylesPart] = []byte(styles[:table+start] + defaultTableHead + styles[table+stop+len("</w:tblStylePr>"):])
}

func (pkg wordPackage) archive() ([]byte, error) {
	var buffer bytes.Buffer
	writer := zip.NewWriter(&buffer)
	for _, name := range slices.Sorted(maps.Keys(pkg)) {
		member, err := writer.Create(name)
		if err != nil {
			return nil, err
		}
		if _, err := member.Write(pkg[name]); err != nil {
			return nil, err
		}
	}
	if err := writer.Close(); err != nil {
		return nil, err
	}
	return buffer.Bytes(), nil
}
