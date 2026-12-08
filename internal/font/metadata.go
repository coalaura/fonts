package font

// Metadata describes a single default face, its names, and optional variations.
type Metadata struct {
	Info       Info
	Variations Variations
	Names      Names
}

// ParseMetadata borrows the selected tables for the duration of the call.
func ParseMetadata(tables map[Tag][]byte) (*Metadata, error) {
	value := Font{tables: tables}

	names, err := value.Names()
	if err != nil {
		return nil, err
	}

	info, err := value.info(names)
	if err != nil {
		return nil, err
	}

	variations, err := value.Variations()
	if err != nil {
		return nil, err
	}

	return &Metadata{Info: *info, Variations: *variations, Names: *names}, nil
}
