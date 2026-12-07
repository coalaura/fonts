package system

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
)

// Swift provides a Core Text bridge without linking the Go binary to a C ABI.
// The Apple Command Line Tools are therefore a runtime discovery dependency.
const coreTextScript = `
import Foundation
import CoreText

let collection = CTFontCollectionCreateFromAvailableFonts(nil)
let descriptors = CTFontCollectionCreateMatchingFontDescriptors(collection) as? [CTFontDescriptor] ?? []
var sources: [[String: Any]] = []
var seen = Set<String>()
for descriptor in descriptors {
	guard let url = CTFontDescriptorCopyAttribute(descriptor, kCTFontURLAttribute) as? URL else { continue }
	if !seen.insert(url.path).inserted { continue }
	let members = CTFontManagerCreateFontDescriptorsFromURL(url as CFURL) as? [CTFontDescriptor] ?? []
	let indexed = members.isEmpty ? [descriptor] : members
	for (index, member) in indexed.enumerated() {
		sources.append([
			"Path": url.path,
			"Index": members.isEmpty ? -1 : index,
			"Family": CTFontDescriptorCopyAttribute(member, kCTFontFamilyNameAttribute) as? String ?? "",
			"Style": CTFontDescriptorCopyAttribute(member, kCTFontStyleNameAttribute) as? String ?? "",
			"PostScriptName": CTFontDescriptorCopyAttribute(member, kCTFontNameAttribute) as? String ?? ""
		])
	}
}
let data = try JSONSerialization.data(withJSONObject: sources)
FileHandle.standardOutput.write(data)
`

func discover(ctx context.Context) ([]source, error) {
	command := exec.CommandContext(ctx, "/usr/bin/swift", "-")
	command.Stdin = bytes.NewBufferString(coreTextScript)

	var stderr bytes.Buffer

	command.Stderr = &stderr

	output, err := command.Output()

	if ctx.Err() != nil {
		return nil, ctx.Err()
	}

	if err != nil {
		return nil, fmt.Errorf("%w: Core Text bridge: %v: %s; install Apple Command Line Tools with xcode-select --install", ErrUnavailable, err, stderr.String())
	}

	var sources []source

	err = json.Unmarshal(output, &sources)
	if err != nil {
		return nil, fmt.Errorf("%w: Core Text bridge response: %v", ErrUnavailable, err)
	}

	return sources, nil
}
