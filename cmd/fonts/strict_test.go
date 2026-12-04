package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/woff"
	"github.com/coalaura/fonts/woff2"
)

func TestBuiltCLIHeaderSearchFields(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, executable, "")

	names := []string{"validsfnt-001.otf", "validsfnt-002.ttf"}
	fields := []string{"canonical", "searchRange", "entrySelector", "rangeShift"}
	modes := []bool{false, true}

	for _, name := range names {
		for index, field := range fields {
			for _, strict := range modes {
				t.Run(fmt.Sprintf("%s/%s/strict=%t", name, field, strict), func(t *testing.T) {
					canonical := readCLIFile(t, filepath.Join("..", "..", "testdata", "regressions", "woff1", name))
					data := bytes.Clone(canonical)

					if index != 0 {
						offset := 4 + index*2
						binary.BigEndian.PutUint16(data[offset:], binary.BigEndian.Uint16(data[offset:])+1)
						repairCLIHeaderChecksum(t, data)
					}

					input := filepath.Join(t.TempDir(), name)
					writeCLIFile(t, input, data)

					directory := t.TempDir()
					format := strings.TrimPrefix(filepath.Ext(name), ".")
					arguments := []string{"convert", "--to", format, "--out-dir", directory}

					if strict {
						arguments = append(arguments, "--strict")
					}

					arguments = append(arguments, input)
					refused := strict && index != 0

					_, stderr := runCLI(t, executable, !refused, arguments...)

					if index == 0 {
						if stderr != "" {
							t.Fatalf("canonical input warned: %s", stderr)
						}
					} else if !strings.Contains(stderr, "loss: normalized SFNT header search fields") || strings.Count(stderr, "loss:") != 1 {
						t.Fatalf("missing isolated header loss: %s", stderr)
					}

					output := filepath.Join(directory, name)

					if refused {
						if !strings.Contains(stderr, "strict conversion refused") {
							t.Fatalf("missing strict refusal: %s", stderr)
						}

						assertMissing(t, output)

						return
					}

					if !bytes.Equal(readCLIFile(t, output), canonical) {
						t.Fatal("output is not the canonical font")
					}
				})
			}
		}
	}
}

func TestBuiltCLIWrapperVersions(t *testing.T) {
	executable := filepath.Join(t.TempDir(), "fonts")
	buildCLI(t, executable, "")

	names := []string{"validsfnt-001.otf", "validsfnt-002.ttf"}
	versions := [][2]uint16{{9, 27}, {0, 0}, {1, 0}}
	encoders := map[string]func(*fonts.Font) ([]byte, error){"woff": woff.Encode, "woff2": woff2.Encode}
	modes := []bool{false, true}

	for _, name := range names {
		for _, version := range versions {
			for sourceFormat, encode := range encoders {
				t.Run(fmt.Sprintf("%s/%d.%d/%s", name, version[0], version[1], sourceFormat), func(t *testing.T) {
					value := decodeCLIFile(t, filepath.Join("..", "..", "testdata", "regressions", "woff1", name))
					value.SetWOFFMetadata(nil, nil)
					value.SetWOFFVersion(version[0], version[1])

					encoded, err := encode(value)
					if err != nil {
						t.Fatal(err)
					}

					input := filepath.Join(t.TempDir(), "input."+sourceFormat)
					writeCLIFile(t, input, encoded)

					sfntFormat := strings.TrimPrefix(filepath.Ext(name), ".")
					wrapperFormat := "woff2"

					if sourceFormat == "woff2" {
						wrapperFormat = "woff"
					}

					targets := []string{sfntFormat, wrapperFormat}

					for _, target := range targets {
						for _, strict := range modes {
							directory := t.TempDir()
							arguments := []string{"convert", "--to", target, "--out-dir", directory}

							if strict {
								arguments = append(arguments, "--strict")
							}

							arguments = append(arguments, input)
							loss := target == sfntFormat && version != [2]uint16{1, 0}
							refused := strict && loss

							_, stderr := runCLI(t, executable, !refused, arguments...)

							if loss {
								diagnostic := fmt.Sprintf("loss: discarded WOFF wrapper version %d.%d", version[0], version[1])
								if !strings.Contains(stderr, diagnostic) || strings.Count(stderr, "loss:") != 1 {
									t.Fatalf("missing isolated version loss: %s", stderr)
								}
							} else if stderr != "" {
								t.Fatalf("lossless conversion warned: %s", stderr)
							}

							output := filepath.Join(directory, "input."+target)

							if refused {
								if !strings.Contains(stderr, "strict conversion refused") {
									t.Fatalf("missing strict refusal: %s", stderr)
								}

								assertMissing(t, output)

								continue
							}

							decoded := decodeCLIFile(t, output)

							metadata, private := decoded.WOFFMetadata()
							major, minor := decoded.WOFFVersion()

							expectedVersion := version

							if target == sfntFormat {
								expectedVersion = [2]uint16{1, 0}
							}

							if len(metadata) != 0 || len(private) != 0 || [2]uint16{major, minor} != expectedVersion {
								t.Fatal("incorrect output wrapper")
							}

							expectedEncoder := fonts.Encode

							if target == wrapperFormat {
								expectedEncoder = encoders[target]
							}

							expected, err := expectedEncoder(decodeCLIFile(t, input))
							if err != nil || !bytes.Equal(readCLIFile(t, output), expected) {
								t.Fatalf("unexpected output bytes: %v", err)
							}
						}
					}
				})
			}
		}
	}
}

func repairCLIHeaderChecksum(t *testing.T, data []byte) {
	t.Helper()

	count := int(binary.BigEndian.Uint16(data[4:]))

	for index := range count {
		record := data[12+index*16:]
		if string(record[:4]) != "head" {
			continue
		}

		offset := int(binary.BigEndian.Uint32(record[8:])) + 8
		clear(data[offset : offset+4])
		binary.BigEndian.PutUint32(data[offset:], 0xb1b0afba-sfnt.Checksum(data))

		if sfnt.Checksum(data) != 0xb1b0afba {
			t.Fatal("invalid fixture checksum")
		}

		return
	}

	t.Fatal("missing head table")
}
