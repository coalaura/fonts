package woff2dir

import "io"

// Input bounds Brotli input and defers errors returned alongside usable bytes.
type Input struct {
	reader io.LimitedReader
	err    error
}

func (input *Input) Read(data []byte) (int, error) {
	if input.err != nil {
		return 0, input.err
	}

	count, err := input.reader.Read(data)
	if count > 0 {
		// Brotli can lose errors returned with bytes. Defer the error until it
		// needs more input, allowing completed metadata to return successfully.
		input.err = err

		return count, nil
	}

	return count, err
}

func NewInput(reader io.Reader, size int64) *Input {
	return &Input{reader: io.LimitedReader{R: reader, N: size}}
}
