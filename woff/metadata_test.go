package woff

import (
	"strings"
	"testing"
)

func TestMetadata(t *testing.T) {
	valid := []string{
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
		if validMetadata([]byte(data)) {
			t.Errorf("invalid metadata accepted: %s", data)
		}
	}
}
