package system

import (
	"fmt"
	"io"
	"os"

	"github.com/coalaura/fonts"
	"github.com/coalaura/fonts/internal/font"
	"github.com/coalaura/fonts/internal/sfnt"
	"github.com/coalaura/fonts/woff2"
)

// Loader loads selected faces, sharing decompressed WOFF2 collections by source
// path. Its zero value is ready to use. Use one Loader per batch and discard it
// afterward to release the containers and observe subsequent source changes.
// A Loader must not be used concurrently.
type Loader struct {
	collections     map[string]loadedCollection
	parseCollection func([]byte) (*woff2.CollectionDecoder, error)
}

type loadedCollection struct {
	decoder *woff2.CollectionDecoder
	err     error
}

// Load is Face.Load with batch-scoped collection reuse. Identity checks and
// discovery errors apply independently to every face, including cached sources.
func (loader *Loader) Load(face Face) (*fonts.Font, error) {
	if face.loadError != nil {
		return nil, fmt.Errorf("load %s: %w", face.String(), face.loadError)
	}

	value, err := loader.decode(face)
	if err == nil {
		value, err = validateLoadedFace(face, value)
	}

	if err != nil {
		return nil, fmt.Errorf("load %s: %w", face.String(), err)
	}

	return value, nil
}

func (loader *Loader) decode(face Face) (*fonts.Font, error) {
	if cached, ok := loader.collections[face.Path]; ok {
		if cached.err != nil {
			return nil, cached.err
		}

		return cached.decoder.Decode(face.Index)
	}

	data, err := readFontSource(face.Path)
	if err != nil {
		return nil, err
	}

	if len(data) >= 8 && string(data[:8]) == "wOF2ttcf" {
		parse := loader.parseCollection
		if parse == nil {
			parse = woff2.NewCollectionDecoder
		}

		decoder, err := parse(data)

		if loader.collections == nil {
			loader.collections = make(map[string]loadedCollection)
		}

		// Cache container failures, never member decoding or identity failures.
		loader.collections[face.Path] = loadedCollection{decoder: decoder, err: err}

		if err != nil {
			return nil, err
		}

		return decoder.Decode(face.Index)
	}

	if len(data) >= 4 && string(data[:4]) == "ttcf" {
		return sfnt.DecodeCollectionFace(data, face.Index)
	}

	if face.Index != 0 {
		return nil, fmt.Errorf("%w: non-collection index %d", fonts.ErrInvalid, face.Index)
	}

	return fonts.Decode(data)
}

func readFontSource(path string) ([]byte, error) {
	file, err := os.Open(path)
	if err != nil {
		return nil, err
	}

	defer file.Close()

	data, err := io.ReadAll(io.LimitReader(file, font.MaxSize+1))
	if err != nil {
		return nil, err
	}

	if len(data) > font.MaxSize {
		return nil, fonts.ErrLimit
	}

	return data, nil
}
