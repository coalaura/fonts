package woff

import (
	"bytes"
	"encoding/xml"
	"errors"
	"io"
	"strings"
	"unicode/utf8"
)

type metadataRule struct {
	name       string
	children   string
	required   string
	attributes string
	mandatory  string
	text       bool
}

type metadataElement struct {
	rule int
	seen uint32
}

var metadataRules = [...]metadataRule{
	{name: "metadata", children: "uniqueid vendor credits description license copyright trademark licensee extension", attributes: "version", mandatory: "version"},
	{name: "uniqueid", attributes: "id", mandatory: "id"},
	{name: "vendor", attributes: "name url dir class", mandatory: "name"},
	{name: "credits", children: "credit", required: "credit"},
	{name: "credit", attributes: "name url role dir class", mandatory: "name"},
	{name: "description", children: "text", required: "text", attributes: "url"},
	{name: "license", children: "text", attributes: "url id"},
	{name: "copyright", children: "text", required: "text"},
	{name: "trademark", children: "text", required: "text"},
	{name: "licensee", attributes: "name dir class", mandatory: "name"},
	{name: "extension", children: "name item", required: "item", attributes: "id"},
	{name: "item", children: "name value", required: "name value", attributes: "id"},
	{name: "name", attributes: "xml:lang dir class", text: true},
	{name: "value", attributes: "xml:lang dir class", text: true},
	{name: "text", children: "div span", attributes: "xml:lang dir class", text: true},
	{name: "div", children: "div span", attributes: "dir class", text: true},
	{name: "span", children: "span", attributes: "dir class", text: true},
}

// Metadata is optional: schema or XML errors discard only this block, never
// otherwise valid font tables or private bytes. No external entities are read.
func validMetadata(data []byte) bool {
	valid, err := validateMetadata(data)

	return valid && err == nil
}

func validateMetadata(data []byte) (bool, error) {
	if !utf8.Valid(data) {
		return false, nil
	}

	expanded, err := expandMetadata(data)
	if err != nil {
		return false, err
	}

	return validExpandedMetadata(expanded), nil
}

func validExpandedMetadata(data []byte) bool {
	if !utf8.Valid(data) {
		return false
	}

	data = bytes.TrimPrefix(data, []byte{0xef, 0xbb, 0xbf})
	decoder := xml.NewDecoder(bytes.NewReader(data))
	stack := make([]metadataElement, 0, 8)
	root := false

	for {
		token, err := decoder.Token()
		if errors.Is(err, io.EOF) {
			return root && len(stack) == 0
		}

		if err != nil {
			return false
		}

		switch element := token.(type) {
		case xml.Directive:
			return false
		case xml.StartElement:
			index := metadataRuleIndex(element.Name.Local)
			if element.Name.Space != "" || index < 0 || !validAttributes(element, &metadataRules[index]) {
				return false
			}

			if len(stack) == 0 {
				if root || index != 0 {
					return false
				}

				root = true
			} else {
				parent := &stack[len(stack)-1]
				rule := &metadataRules[parent.rule]

				if !containsWord(rule.children, element.Name.Local) {
					return false
				}

				if parent.rule == 0 && element.Name.Local != "extension" && parent.seen&(1<<index) != 0 {
					return false
				}

				parent.seen |= 1 << index
			}

			stack = append(stack, metadataElement{rule: index})
		case xml.EndElement:
			if len(stack) == 0 {
				return false
			}

			current := stack[len(stack)-1]

			for child := range strings.FieldsSeq(metadataRules[current.rule].required) {
				if current.seen&(1<<metadataRuleIndex(child)) == 0 {
					return false
				}
			}

			stack = stack[:len(stack)-1]
		case xml.CharData:
			if len(stack) == 0 || !metadataRules[stack[len(stack)-1].rule].text {
				if len(bytes.TrimSpace(element)) != 0 {
					return false
				}
			}
		}
	}
}

func validAttributes(element xml.StartElement, rule *metadataRule) bool {
	seen := make(map[xml.Name]struct{}, len(element.Attr))

	for _, attribute := range element.Attr {
		if _, exists := seen[attribute.Name]; exists {
			return false
		}

		seen[attribute.Name] = struct{}{}

		// Namespace declarations are XML syntax, not metadata schema attributes.
		if attribute.Name.Space == "xmlns" || attribute.Name.Space == "" && attribute.Name.Local == "xmlns" {
			if attribute.Name.Local == "xml" && attribute.Value != "http://www.w3.org/XML/1998/namespace" {
				return false
			}

			continue
		}

		name := attribute.Name.Local

		if attribute.Name.Space == "http://www.w3.org/XML/1998/namespace" {
			name = "xml:" + name
		} else if attribute.Name.Space != "" {
			return false
		}

		// WOFF also accepts legacy unprefixed language attributes.
		if name == "lang" {
			name = "xml:lang"
		}

		if !containsWord(rule.attributes, name) {
			return false
		}

		if name == "version" && attribute.Value != "1.0" || name == "dir" && attribute.Value != "ltr" && attribute.Value != "rtl" {
			return false
		}
	}

	if rule.mandatory != "" {
		for _, attribute := range element.Attr {
			if attribute.Name.Space == "" && attribute.Name.Local == rule.mandatory {
				return true
			}
		}

		return false
	}

	return true
}

func metadataRuleIndex(name string) int {
	for index := range metadataRules {
		if metadataRules[index].name == name {
			return index
		}
	}

	return -1
}

func containsWord(words, word string) bool {
	for candidate := range strings.FieldsSeq(words) {
		if candidate == word {
			return true
		}
	}

	return false
}
