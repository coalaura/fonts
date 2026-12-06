package font

// Metadata describes a single default face and its optional variations.
type Metadata struct {
	Info       Info
	Variations Variations
}

// ParseMetadata borrows the selected tables for the duration of the call.
func ParseMetadata(tables map[Tag][]byte) (*Metadata, error) {
	value := Font{tables: tables}

	info, err := value.Info()
	if err != nil {
		return nil, err
	}

	variations, err := value.Variations()
	if err != nil {
		return nil, err
	}

	return &Metadata{Info: *info, Variations: *variations}, nil
}
