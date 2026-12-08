package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
)

type batchDirectory struct {
	path    string
	info    os.FileInfo
	indices []int
}

func checkBatchDestinations(jobs []conversion) {
	directories := make([]batchDirectory, 0, len(jobs))

	for index := range jobs {
		parent := filepath.Dir(jobs[index].output)

		err := os.MkdirAll(parent, 0755)
		if err != nil {
			jobs[index].err = err

			continue
		}

		info, err := os.Stat(parent)
		if err != nil {
			jobs[index].err = err

			continue
		}

		group := -1

		for previous := range directories {
			if os.SameFile(info, directories[previous].info) {
				group = previous

				break
			}
		}

		if group < 0 {
			group = len(directories)
			directories = append(directories, batchDirectory{path: parent, info: info})
		}

		directories[group].indices = append(directories[group].indices, index)
	}

	for index := range directories {
		directory := &directories[index]
		if len(directory.indices) < 2 {
			continue
		}

		err := checkDestinationNames(jobs, directory)
		if err != nil {
			for _, jobIndex := range directory.indices {
				jobs[jobIndex].err = err
			}
		}
	}
}

func checkDestinationNames(jobs []conversion, directory *batchDirectory) error {
	// A private child inherits this directory's filename matching rules, including
	// case folding and normalization. Let the filesystem compare the actual names.
	probe, err := os.MkdirTemp(directory.path, ".fonts-preflight-*")
	if err != nil {
		return err
	}

	defer os.RemoveAll(probe)

	for _, index := range directory.indices {
		name := filepath.Join(probe, filepath.Base(jobs[index].output))

		file, createErr := os.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if os.IsExist(createErr) {
			data, readErr := os.ReadFile(name)
			if readErr != nil {
				return readErr
			}

			previous, parseErr := strconv.Atoi(string(data))
			if parseErr != nil {
				return parseErr
			}

			collision := fmt.Errorf("duplicate batch destination %s: %s and %s", jobs[index].output, jobs[previous].input, jobs[index].input)

			jobs[index].err = collision
			jobs[previous].err = collision

			continue
		}

		if createErr != nil {
			jobs[index].err = createErr

			continue
		}

		_, writeErr := file.WriteString(strconv.Itoa(index))
		closeErr := file.Close()

		if writeErr != nil {
			return writeErr
		}

		if closeErr != nil {
			return closeErr
		}
	}

	return nil
}
