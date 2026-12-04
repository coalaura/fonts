package woff

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"encoding/xml"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/coalaura/fonts/internal/font"
)

func TestMetadata(t *testing.T) {
	valid := []string{
		`<?xml version="1.0"?><!DOCTYPE metadata [<?license retain XML?><!ENTITY license "All rights reserved.">]><metadata version="1.0"><license><text>&license;</text></license></metadata>`,
		`<!DOCTYPE metadata [<?license keep?>]><metadata version="1.0"><license><text>License</text></license></metadata>`,
		`<!DOCTYPE metadata [<?before < > ] [ ' " &undefined;?><!ENTITY license "License"><?after?><!ENTITY owner "Owner">]><metadata version="1.0"><license><text>&license; &owner;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!-- ] > <?ignored?> --><!ENTITY license "License"><?after ] > [ < '?>]><metadata version="1.0"><license><text>&license;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY owner "Example &amp; Company"><!ENTITY license "Licensed by &owner;">]><metadata version="1.0"><license><text>&license;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY text "<span>License</span>">]><metadata version="1.0"><license><text>&text;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY text "&#60;span>License&#60;/span>">]><metadata version="1.0"><license><text>&text;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY quote '&quot;quoted&quot;'><!ENTITY owner 'Company "Name"'>]><metadata version="1.0"><vendor name="&owner;"/><license><text>&quote; <![CDATA[&undefined;]]><!-- &undefined; --></text></license></metadata>`,
		`<!DOCTYPE metadata SYSTEM "https://invalid.example/never-fetch.dtd"><metadata version="1.0"/>`,
		`<metadata version="1.0"/>`,
		`<metadata xmlns="" xmlns:xml="http://www.w3.org/XML/1998/namespace" version="1.0"><description><text xml:lang="en">text</text></description></metadata>`,
		`<metadata version="1.0"><description><text>` + strings.Repeat("<div>", 300) + strings.Repeat("</div>", 300) + `</text></description></metadata>`,
		`<?xml version="1.0" encoding="UTF-8"?><metadata version="1.0"><uniqueid id="test"/><vendor name="vendor"/><credits><credit name="designer"/></credits><description><text lang="en">legacy <div dir="rtl"><span>text</span></div></text></description><license/><copyright><text>copyright</text></copyright><trademark><text>trademark</text></trademark><licensee name="test"/></metadata>`,
		`<metadata version="1.0"><extension id="test"><name xml:lang="en">Extension</name><item><name>Name</name><value>Value</value></item></extension><extension><item><name>name</name><value>value</value></item></extension></metadata>`,
	}

	for _, data := range valid {
		if !validMetadata([]byte(data)) {
			t.Errorf("valid metadata rejected: %s", data)
		}
	}

	invalid := []string{
		`<!DOCTYPE metadata [<!ENTITY logo SYSTEM "logo.png" NDATA>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY logo SYSTEM "logo.png" NDATA image extra>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY logo SYSTEM "logo.png"NDATA image>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY logo "logo.png" NDATA image>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<?xml version="1.0"?>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<?XML?>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<??>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<?license missing-end>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [nonsense]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY name"value">]><metadata version="1.0"/>`,
		"<!DOCTYPE metadata [<!ENTITY unused '\xff'>]><metadata version=\"1.0\"/>",
		"<!DOCTYPE metadata [<!ENTITY unused '\x00'>]><metadata version=\"1.0\"/>",
		`<metadata version="1.0"/><!DOCTYPE metadata>`,
		`<!DOCTYPE metadata [<!ENTITY loop "&loop;">]><metadata version="1.0"><license><text>&loop;</text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY open "<span>">]><metadata version="1.0"><license><text>&open;invalid</span></text></license></metadata>`,
		`<!DOCTYPE metadata [<!ENTITY text "<unknown/>">]><metadata version="1.0"><license><text>&text;</text></license></metadata>`,
		`<metadata version="1.0" xmlns:a="urn:test" xmlns:a="urn:test"/>`,
		`<metadata version="1.0"><description><text xml:lang="en" xml:lang="fr">text</text></description></metadata>`,
		``,
		`<metadata/>`,
		`<metadata version="2.0"/>`,
		`<metadata version="1.0"/><metadata version="1.0"/>`,
		`<metadata version="1.0">unexpected text</metadata>`,
		`<metadata version="1.0"><unknown/></metadata>`,
		`<metadata version="1.0"><description/></metadata>`,
		`<metadata version="1.0"><description><text dir="up">text</text></description></metadata>`,
		`<metadata version="1.0"><vendor/></metadata>`,
		`<metadata version="1.0"><vendor name="one"/><vendor name="two"/></metadata>`,
		`<metadata version="1.0"><credits/></metadata>`,
		`<metadata version="1.0"><extension/></metadata>`,
		`<metadata version="1.0"><extension><item><name>Name</name></item></extension></metadata>`,
		`<metadata version="1.0"><license unknown="bad"/></metadata>`,
		`<metadata version="1.0" version="1.0"/>`,
		`<metadata version="1.0"><license></metadata>`,
		`<?xml version="1.0" encoding="ISO-8859-1"?><metadata version="1.0"/>`,
		"<metadata version=\"1.0\">\xff</metadata>",
	}

	for _, data := range invalid {
		valid, err := validateMetadata([]byte(data))
		if valid || err != nil {
			t.Errorf("invalid optional metadata must be ignored: %s: %v", data, err)
		}
	}
}

func TestUnparsedMetadataEntities(t *testing.T) {
	value := loadFont(t, "SourceSerif4-Regular.otf")

	base, err := Encode(value)
	if err != nil {
		t.Fatal(err)
	}

	identifiers := []string{`SYSTEM "https://invalid.example/logo.png"`, `PUBLIC "logo" "file:///never-read.png"`}
	orders := []bool{false, true}

	for _, identifier := range identifiers {
		for _, notationFirst := range orders {
			entity := `<!ENTITY logo ` + identifier + ` NDATA image>`
			notation := `<!NOTATION image SYSTEM "image/png">`
			declarations := entity + notation

			if notationFirst {
				declarations = notation + entity
			}

			metadata := []byte(`<!DOCTYPE metadata [` + declarations + `]><metadata version="1.0"><copyright><text>Copyright Example. All rights reserved.</text></copyright></metadata>`)
			value.SetWOFFMetadata(metadata, nil)

			_, err := Encode(value)
			if !errors.Is(err, font.ErrUnsupported) {
				t.Fatalf("encode %s: %v", metadata, err)
			}

			var compressed bytes.Buffer

			writer := zlib.NewWriter(&compressed)

			_, err = writer.Write(metadata)
			if err != nil {
				t.Fatal(err)
			}

			err = writer.Close()
			if err != nil {
				t.Fatal(err)
			}

			data := bytes.Clone(base)
			data = append(data, make([]byte, align4(len(data))-len(data))...)
			binary.BigEndian.PutUint32(data[24:], uint32(len(data)))
			binary.BigEndian.PutUint32(data[28:], uint32(compressed.Len()))
			binary.BigEndian.PutUint32(data[32:], uint32(len(metadata)))
			data = append(data, compressed.Bytes()...)
			binary.BigEndian.PutUint32(data[8:], uint32(len(data)))

			decoded, err := Decode(data)
			if !errors.Is(err, font.ErrUnsupported) || decoded != nil {
				t.Fatalf("decode %s: font=%v error=%v", metadata, decoded, err)
			}
		}
	}
}

func TestMetadataEntityLimits(t *testing.T) {
	var declarations strings.Builder

	declarations.WriteString(`<!DOCTYPE metadata [<!ENTITY e0 "license">`)

	for index := 1; index < 20; index++ {
		fmt.Fprintf(&declarations, `<!ENTITY e%d "&e%d;&e%d;">`, index, index-1, index-1)
	}

	declarations.WriteString(`]><metadata version="1.0"><license><text>&e19;</text></license></metadata>`)

	_, err := validateMetadata([]byte(declarations.String()))
	if !errors.Is(err, font.ErrLimit) {
		t.Fatalf("entity amplification not bounded: %v", err)
	}

	external := []string{
		`<!DOCTYPE metadata [<?license keep?><!ELEMENT metadata EMPTY>]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<?license keep?><!ENTITY % license "License">]><metadata version="1.0"/>`,
		`<!DOCTYPE metadata [<!ENTITY external SYSTEM "file:///etc/passwd">]><metadata version="1.0"><license><text>&external;</text></license></metadata>`,
		`<!DOCTYPE metadata SYSTEM "https://invalid.example/never-fetch.dtd"><metadata version="1.0"><license><text>&external;</text></license></metadata>`,
	}

	for _, data := range external {
		_, err := validateMetadata([]byte(data))
		if !errors.Is(err, font.ErrUnsupported) {
			t.Fatalf("unresolvable metadata silently discarded: %v", err)
		}
	}
}

func TestExpandedDuplicateAttributes(t *testing.T) {
	element := xml.StartElement{
		Name: xml.Name{Local: "text"},
		Attr: []xml.Attr{
			{Name: xml.Name{Space: "http://www.w3.org/XML/1998/namespace", Local: "lang"}, Value: "en"},
			{Name: xml.Name{Space: "http://www.w3.org/XML/1998/namespace", Local: "lang"}, Value: "fr"},
		},
	}

	if validAttributes(element, &metadataRules[metadataRuleIndex("text")]) {
		t.Fatal("duplicate expanded attribute accepted")
	}
}

func BenchmarkMetadataAttributes(b *testing.B) {
	var document strings.Builder

	document.WriteString(`<metadata version="1.0"`)

	for index := range 10000 {
		fmt.Fprintf(&document, ` xmlns:p%d="urn:%d"`, index, index)
	}

	document.WriteString(`/>`)
	data := []byte(document.String())

	b.ReportAllocs()

	for b.Loop() {
		if !validMetadata(data) {
			b.Fatal("valid namespace declarations rejected")
		}
	}
}
