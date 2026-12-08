<picture>
  <source media="(prefers-color-scheme: dark)" srcset=".github/banner.svg">
  <source media="(prefers-color-scheme: light)" srcset=".github/banner-light.svg">
  <img alt="fonts - read, edit and convert fonts in Go, with the o drawn as editable Bezier outlines" src=".github/banner-light.svg">
</picture>

Pure-Go library and CLI for decoding, inspecting, editing, creating and converting TrueType (`.ttf`), OpenType CFF/CFF2 (`.otf`), WOFF 1.0 (`.woff`) and WOFF 2.0 (`.woff2`) fonts with no CGO dependency.

## Features

- **Shared editable model**: Decode `.ttf`, `.otf`, `.woff` and `.woff2` files into a single `*fonts.Font` representation and re-encode to any supported container.
- **Outline conversion**: Convert between TrueType (`glyf`/`loca`) and OpenType CFF/CFF2 outlines while preserving glyph IDs, OpenType layout (`GSUB`/`GPOS`), vertical metrics and variable-font axes and deltas.
- **Explicit loss reporting**: Cross-flavor conversions return a `*fonts.ConversionReport` detailing curve approximation, coordinate quantization, removed hints, dropped tables and regenerated glyph names, with an optional strict mode.
- **Pure-Go WOFF 2.0**: Full WOFF 2.0 encoding and decoding, including `glyf`/`loca` and `hmtx` transforms, Brotli compression, metadata/private data and font collections.
- **Pure-Go WOFF 1.0**: Single-face static and variable fonts with per-table zlib compression, validated checksums, and metadata/private data preserved across WOFF and WOFF2.
- **Inspection, editing and creation**: Read and modify font info, names, character maps, horizontal and vertical metrics, unhinted outlines, variation metadata, layout tables and raw SFNT tables or create static fonts from cubic outlines.
- **Safe batch CLI**: Convert multiple font files with content-based format detection, atomic writes and overwrite protection.

## Installation

### Library

```sh
go get github.com/coalaura/fonts
```

Requires Go 1.26 or newer (see `go.mod`).

### CLI

Download a prebuilt signed binary for Linux, macOS or Windows (`amd64` and `arm64`) from [GitHub Releases](https://github.com/coalaura/fonts/releases).

## CLI Usage

```sh
fonts list [--family NAME]
fonts export --to <ttf|otf|woff|woff2> [--out-dir DIR] [--all] [--style STYLE|all] [--weight WEIGHT[,WEIGHT...]|all] [--woff-quality N] [--woff2-quality N] [--strict] NAME
fonts convert --to <ttf|otf|woff|woff2> [--out-dir DIR] [--woff-quality N] [--woff2-quality N] [--strict] FILE...
fonts render FONT [COMPANION...] [-o PATH]
```

### Examples

List an installed family's faces, then export its regular face (the family must be installed):

```sh
fonts list --family "Source Serif 4"
fonts export --to woff2 --style Regular --weight 400 "Source Serif 4"
```

Export every installed face of a family, both regular-weight styles, or a selection of weights into separate directories:

```sh
fonts export --to woff2 --all --out-dir family "Source Serif 4"
fonts export --to woff2 --all --weight 400 --out-dir regular "Source Serif 4"
fonts export --to woff2 --weight 400,700 --out-dir selected "Source Serif 4"
```

`--all`, `--style all`, `--weight all`, and comma-separated weight lists enable batch export of an exact, case-insensitive family name. An exact style filter and selected weights apply together. Weight lists trim whitespace and ignore duplicates; empty entries and `all` mixed with numbers are rejected. Every explicitly requested weight must have a matching installed face after style filtering, or export stops before writing any files. Variable fonts match only their installed default weight and are exported once as complete variable faces.

Without a batch selector, you can also pass an exact PostScript name from the listing, such as `SourceSerif4-Regular`; an exact PostScript match takes precedence over a same-named family. Export defaults to the current directory and names each output after its PostScript name, with filename-unsafe characters replaced by underscores. Ambiguous queries print candidate styles, weights, PostScript names, source paths and collection indices. Only ambiguous family lookups include a `--all` hint; duplicate PostScript-name installations remain ambiguous without that hint. Batch destinations are checked together for collisions before conversion, and failures identify their source faces. Shared WOFF2 collections are read and decompressed once per batch export, and only selected members are decoded; a failed member does not prevent healthy siblings from exporting. Discovery runtime requirements are listed under [Installed fonts](#installed-fonts).

Render a self-contained PNG type specimen beside the input as `ComicCode.png`:

```sh
fonts render ComicCode.otf
```

Compare same-family companion styles on one sheet:

```sh
fonts render ComicCode-Regular.otf ComicCode-Italic.otf -o comic-code.png
```

Rendering accepts TTF, OTF, WOFF1 and WOFF2. The first font is the primary face; companions must share its family name. Variable fonts show their default and contrasting axis settings, using named instances when available. The opaque 1600 px-wide sheet grows to fit its content, with a glyph repertoire replacing prose for limited-coverage fonts. `-o` (or `--output`) selects the PNG path; existing files are never overwritten.

Convert a font to WOFF2 beside the input file:

```sh
fonts convert --to woff2 SourceSerif4-Regular.ttf
```

Convert WOFF2 to WOFF1 with zlib level 9, retaining valid metadata and private data:

```sh
fonts convert --to woff --woff-quality 9 --strict SourceSerif4Variable-Roman.otf.woff2
```

Decode a WOFF1 font to uncompressed SFNT:

```sh
fonts convert --to ttf SourceSerif4-Regular.woff
```

Batch-convert multiple fonts to OpenType CFF into a separate directory:

```sh
fonts convert --to otf --out-dir dist *.ttf
```

Refuse conversion if losses or geometric approximations are reported:

```sh
fonts convert --to woff2 --strict SourceSerif4-Regular.ttf
```

### Flags

| Flag | Description |
| --- | --- |
| `--to FORMAT` | Required. Output format: `ttf`, `otf`, `woff` or `woff2`. |
| `--out-dir DIR` | Output directory. Defaults to each input file's directory for `convert`, or the current directory for `export`. |
| `--family NAME` | `list`: filter by exact family name, case-insensitively. |
| `--all` | `export`: export every matching installed face of an exact family, one file per face. |
| `--style STYLE` | `export`: exact subfamily/style name, case-insensitively, or `all` to enable batch export. |
| `--weight WEIGHT` | `export`: OpenType weight from `1` to `1000`, such as `400` (regular) or `700` (bold). A comma-separated list or `all` enables batch export. |
| `--woff-quality N` | WOFF1-only zlib level `0`-`9`, default `6`. Level `0` stores tables raw; metadata still uses zlib framing. |
| `--woff2-quality N` | WOFF2-only Brotli level `0`-`11`, default `9`. Level `11` is the slower, smaller option. |
| `--strict` | Reject reported conversion losses and geometric approximations. |
| `--version` | Print the CLI version. |
| `--help` | Show help for the CLI or a subcommand. |

### Behavior

- **Content detection**: Input formats are detected from file headers rather than file extensions.
- **Outline flavor**: Converting to `woff` or `woff2` preserves the input font's outline flavor (`TrueType` or `CFF`, including CFF2). Converting to `ttf` or `otf` converts outlines when the source flavor differs.
- **Overwrite safety**: Outputs are published atomically from sibling temporary files without replacing existing destinations, including files created after preflight. Duplicate batch destinations are checked using the destination filesystem's filename matching rules. Input aliases (including symbolic and hard links) are rejected. On filesystems with POSIX permissions, temporary and final files are owner-only, subject to the caller's umask; FAT/exFAT permissions follow the volume's mount policy.
- **Loss reporting**: Reported losses (such as removed native hints, stripped `DSIG` signatures, discarded WOFF metadata/private data or curve approximation) are printed to `stderr`. Passing `--strict` fails those files instead of writing them. Valid metadata, private data and wrapper versions are retained between WOFF and WOFF2; uncompressed SFNT cannot carry these wrapper fields.
- **Strict guarantee**: Strict mode rejects reported conversion losses and geometric approximations; it does not guarantee identical rendering. When a font lacks explicit vertical metrics, renderers may synthesize different glyph positions after TTF/OTF conversion, even when no loss is reported. Fonts with explicit vertical metrics retain those metrics across conversion.
- **Collections**: `convert` and `render` do not accept collections directly. `export` loads the selected installed TTC/OTC member; library callers can also use the collection APIs.
- **Installed faces**: `list` and `export` never substitute another family or style. Variable fonts represent complete faces at their default metadata, not separate synthesized styles or named instances; export retains their axes and named instances. Export uses the same compression options, loss reporting, strict checks and atomic overwrite protection as `convert`.

## Library Usage

Minimal example, preserving the input outline flavor while encoding WOFF2:

```go
package main

import (
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func main() {
	data, err := os.ReadFile("input.ttf")
	if err != nil {
		panic(err)
	}

	face, err := fonts.Decode(data)
	if err != nil {
		panic(err)
	}

	output, err := woff2.Encode(face)
	if err != nil {
		panic(err)
	}

	err = os.WriteFile("output.woff2", output, 0600)
	if err != nil {
		panic(err)
	}
}
```

### Packages

| Package | Purpose |
| --- | --- |
| `github.com/coalaura/fonts` | Shared `*Font` model, format auto-detection (`Decode`, `Read`, `DecodeCollection`), SFNT encoding (`Encode`, `EncodeCollection`), font creation (`Create`, `New`), shared types and sentinel errors. |
| `github.com/coalaura/fonts/ttf` | TrueType (`glyf`/`loca`) `Codec`, `Decode`, `Encode`, `DecodeCollection` and `EncodeCollection`. |
| `github.com/coalaura/fonts/otf` | OpenType CFF/CFF2 `Codec`, `Decode`, `Encode`, `DecodeCollection` and `EncodeCollection`. |
| `github.com/coalaura/fonts/woff` | Pure-Go single-face WOFF 1.0 `Codec`, `Decode`, `Encode` and `EncodeWithQuality`. |
| `github.com/coalaura/fonts/woff2` | Pure-Go WOFF 2.0 `Codec`, `Decode`, `Encode`, `DecodeCollection` and `EncodeCollection`. |
| `github.com/coalaura/fonts/system` | Installed-face discovery (`List`, `Find`) and source-preserving `Face.Load`. |

### Installed fonts

`system.List(ctx)` returns faces in deterministic family/style/weight/PostScript-name/path/index order. `system.Find(ctx, system.Query{...})` reads metadata without decoding outlines. `Query.Name` tries an exact, case-sensitive PostScript name first, then an exact, case-insensitive family name. Use `Query.PostScriptName` or `Query.Family` to choose explicitly; specify only one of these three name fields. Optional `Style` matches the subfamily exactly, case-insensitively, and `Weight` is an OpenType weight from 1 to 1000 (zero means any).

```go
package example

import (
	"context"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/system"
)

func loadInstalled(ctx context.Context) (*fonts.Font, error) {
	face, err := system.Find(ctx, system.Query{Family: "Source Serif 4", Style: "Regular", Weight: 400})
	if err != nil {
		return nil, err
	}

	return face.Load()
}
```

The loaded `*fonts.Font` can be passed directly to `render.NewFace`, encoded, or edited. `Face.Path` and its zero-based `Face.Index` identify the source, including the selected member of a TTC/OTC. Loading retains the complete variable face, axes and named instances; it does not instantiate a named instance. Source errors include the face's names, path and index. Unsupported or unreadable sources remain listed when native metadata is available, and fail explicitly on load. A source whose identifying metadata changes between discovery and load is rejected.

Use `errors.Is(err, system.ErrNotFound)` for no matches and `errors.Is(err, system.ErrAmbiguous)` for multiple matches. `errors.As` into `*system.AmbiguousError` exposes all candidates in `Faces`; duplicate installations are intentionally ambiguous. Unavailable discovery returns `system.ErrUnavailable` with recovery instructions. Context cancellation propagates from discovery.

All three backends support `CGO_ENABLED=0` builds. Discovery uses the current user's native font catalog and has these runtime requirements:

| Platform | Discovery and runtime dependency |
| --- | --- |
| Linux | Fontconfig's `fc-list` on `PATH`; install the distribution's `fontconfig` package. Fontconfig configuration, including current-user font directories, is respected. |
| macOS | Core Text through `/usr/bin/swift`; install Apple's Command Line Tools with `xcode-select --install` if unavailable. The Swift/Core Text bridge runs at discovery time. |
| Windows | Windows 10 or Windows Server 2016 or later is required by the Go toolchain. Discovery uses the system `dwrite.dll` (DirectWrite), with `IDWriteFactory3` to include current-user installed fonts and exclude downloadable fonts when available. No helper executable is required. |

Run the opt-in native smoke test with `FONTS_NATIVE_TEST=1 go test -v -run '^TestNativeDiscovery$' ./system` (set the environment variable separately in PowerShell). CI runs native discovery on Linux, macOS and Windows. Lookup, collection export and variable-export fixture tests do not depend on the runner's installed fonts.

### Decoding, Converting and Encoding

`fonts.Decode` and `fonts.Read` automatically detect TrueType, OpenType CFF/CFF2, WOFF 1.0 and WOFF 2.0 inputs. Use `ttf.Encode`, `otf.Encode`, `woff.Encode` or `woff2.Encode` for format-specific encoding or `fonts.Encode` to write an uncompressed SFNT preserving the font's current flavor.

For directory scans, `fonts.ReadMetadataFile(path)` or `fonts.ReadMetadata(readerAt, size)` reads only default-face information and variation axes/instances. Static fonts have empty variations; collections return `ErrCollection`. These APIs validate directory bounds, size limits and consumed metadata, including selected SFNT/WOFF table checksums, but do not validate unrelated tables, padding, whole-font checksums or optional container metadata. WOFF2 streams through the last required table without reconstructing outlines; metadata near the end can require nearly all compressed input, and Brotli may read ahead. Unconsumed stream data and its end marker are not checked. Use full decoding when full validation is needed.

```go
metadata, err := fonts.ReadMetadataFile("SourceSerif4Variable-Roman.otf.woff2")
if err != nil {
	panic(err)
}

fmt.Printf("%s: default weight %d\n", metadata.Info.Family, metadata.Info.Weight)
for _, axis := range metadata.Variations.Axes {
	if axis.Tag == "wght" {
		fmt.Printf("wght range: %g-%g\n", axis.Minimum, axis.Maximum)
	}
}
```

`woff.EncodeWithQuality(face, quality)` accepts zlib levels `0`-`9`; `woff.Encode` and `woff.Codec.Encode` default to `6`. Invalid levels return `ErrInvalid`. Tables retain their contents except for SFNT `head` checksum adjustment and removal of invalidated `DSIG` signatures. Metadata must be UTF-8 WOFF metadata XML when encoding. When decoding, invalid optional metadata content is ignored, while invalid container layout, table checksums, decompressed lengths and size-limit violations are errors.

`woff2.EncodeWithQuality(face, quality)` and `woff2.EncodeCollectionWithQuality(collection, quality)` accept Brotli levels `0`-`11` for both font data and metadata. The existing encoding APIs use level `9`; level `11` is slower and generally smaller. Invalid levels return `ErrInvalid`.

```go
package main

import (
	"fmt"
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/woff2"
)

func main() {
	data, err := os.ReadFile("SourceSerif4-Regular.ttf")
	if err != nil {
		panic(err)
	}

	face, err := fonts.Decode(data)
	if err != nil {
		panic(err)
	}

	converted, report, err := face.Convert(fonts.CFF, fonts.ConvertOptions{
		Tolerance: 0.25,
	})
	if err != nil {
		panic(err)
	}

	for _, loss := range report.Losses {
		fmt.Println("loss:", loss)
	}

	output, err := woff2.Encode(converted)
	if err != nil {
		panic(err)
	}

	err = os.WriteFile("SourceSerif4-Regular.woff2", output, 0644)
	if err != nil {
		panic(err)
	}
}
```

`ttf.Encode` and `otf.Encode` require the font's flavor to match (`fonts.TrueType` or `fonts.CFF`) and return `fonts.ErrOutlineConversion` otherwise.

### Inspecting and Editing Fonts

A `*fonts.Font` owns its tables: accessors return independent copies and setters copy their inputs. Concurrent reads are safe, while edits require external synchronization. Modifying any table other than `DSIG` automatically removes any existing `DSIG` signature table.

```go
info, err := face.Info()
if err != nil {
	return err
}

info.Family = "Custom Serif"

err = face.SetInfo(*info)
if err != nil {
	return err
}

coords := map[fonts.Tag]float64{"wght": 700}

outline, err := face.Outline(glyphID, coords)
if err != nil {
	return err
}

metrics, err := face.MetricsAt(false, coords)
if err != nil {
	return err
}

_ = outline.Bounds()
_ = metrics[glyphID]
```

Common methods on `*fonts.Font`:

- **Metadata and names**: `Info`, `SetInfo`, `Names`, `SetName`, `WOFFMetadata`, `SetWOFFMetadata`, `WOFFVersion`, `SetWOFFVersion`.
- **Character maps and glyphs**: `CharacterMap`, `SetCharacterMap` (preserves format 14 variation-selector mappings), `GlyphCount`, `GlyphNames`, `GlyphOffsets`.
- **Outlines and metrics**: `Outline`, `SetOutlines`, `TrueTypeGlyph`, `Metrics`, `MetricsAt`, `SetMetrics`, `UnitsPerEm`.
- **Variations and layout**: `IsVariable`, `Variations`, `NormalizeCoordinates`, `Layout` (`"GSUB"` or `"GPOS"`).
- **Raw tables and validation**: `Tags`, `HasTable`, `Table`, `SetTable`, `DeleteTable`, `Clone`, `Validate`, `DataSize`, `Flavor`.

### Creating a Font from Outlines

`fonts.Create` builds a Unicode static OpenType font from cubic outlines (`fonts.MoveTo`, `fonts.LineTo`, `fonts.CurveTo`, `fonts.ClosePath`). Glyph `0` is the `.notdef` glyph.

```go
glyphA := fonts.Outline{
	Segments: []fonts.Segment{
		{Op: fonts.MoveTo, Points: [3]fonts.Vector{{X: 50, Y: 0}}},
		{Op: fonts.LineTo, Points: [3]fonts.Vector{{X: 250, Y: 700}}},
		{Op: fonts.CurveTo, Points: [3]fonts.Vector{{X: 400, Y: 800}, {X: 450, Y: 300}, {X: 500, Y: 0}}},
		{Op: fonts.ClosePath},
	},
}

spec := fonts.FontSpec{
	Flavor:     fonts.TrueType,
	UnitsPerEm: 1000,
	Family:     "Example",
	Style:      "Regular",
	Glyphs:     []fonts.Outline{{}, glyphA},
	Advances:   []uint16{500, 600},
	Characters: map[rune]uint16{'A': 1},
}

face, report, err := fonts.Create(spec)
if err != nil {
	return err
}

_ = report
```

### Font Collections

SFNT collections (`.ttc`/`.otc`) and WOFF 2.0 collections can be decoded and encoded with `DecodeCollection` and `EncodeCollection`:

```go
collection, err := fonts.DecodeCollection(data)
if err != nil {
	return err
}

for _, face := range collection.Fonts {
	info, err := face.Info()
	if err != nil {
		return err
	}

	fmt.Println(info.Family, info.Subfamily)
}

encoded, err := woff2.EncodeCollection(collection)
if err != nil {
	return err
}
```

### Conversion Options, Reports and Errors

`fonts.ConvertOptions` controls outline conversion:

- `Tolerance`: Maximum cubic-to-quadratic approximation error in font units before integer quantization. `0` defaults to `0.25`.
- `Strict`: When `true`, rejects any conversion that reports information loss or geometric approximation (`fonts.ErrLossyConversion`).

This is the same reported-loss guarantee as CLI `--strict`. Without explicit vertical metrics, renderer-synthesized glyph positions may change after TTF/OTF conversion even if strict conversion succeeds. Even with preserved encoded vertical metrics, callers using FreeType's `vertBearingY` can observe a TTF/CFF2 difference: FreeType 2.13.3 and 2.15.0 can report 60 px for a variable TTF but 50 px for its converted OTF at 100 px/em, while `MetricsAt` preserves the mapped top bearing and advance and HarfBuzz preserves the vertical origin. Strict conversion succeeds in this case because the encoded metrics are preserved; renderer-derived bearings are not guaranteed to match.

`fonts.ConversionReport` summarizes what changed during `Convert`, `Create` or `SetOutlines`:

- `OutlineApproximation`: Maximum geometric curve approximation error in font units.
- `CoordinateQuantization`: Maximum coordinate rounding error in font units.
- `DroppedTables`: SFNT tables removed because they cannot be carried across outline flavors (for example hinting tables).
- `HintsRemoved`: Whether native TrueType or CFF hints were discarded.
- `GlyphNamesRegenerated`: Whether glyph names had to be synthesized.
- `Losses`: Human-readable descriptions of all reported losses.

Sentinel errors exported by `github.com/coalaura/fonts`:

| Error | Meaning |
| --- | --- |
| `ErrInvalid` | Input data, table structure or arguments are invalid. |
| `ErrUnsupported` | Requested font feature or operation is not supported. |
| `ErrOutlineConversion` | Encoder flavor does not match the font's outline flavor; call `Convert` first. |
| `ErrCollection` | Input is a font collection; use `DecodeCollection` instead of `Decode`. |
| `ErrLimit` | Input or reconstructed data exceeds the `256 MiB` resource limit. |
| `ErrUnrepresentable` | Font cannot be represented in the target outline flavor (for example bitmap-only fonts). |
| `ErrLossyConversion` | Strict mode rejected a conversion that would lose information. |

## License

Licensed under the [Mozilla Public License 2.0](LICENSE).
