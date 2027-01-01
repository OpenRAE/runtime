package main

import "os"

func expectedNames(p releaseProfile, tag string) (map[string]string, error) {
	version, err := releaseVersion(tag, p)
	if err != nil {
		return nil, err
	}
	names := map[string]string{sourceRole: "runtime-" + version + "-source.tar.gz"}
	for _, target := range p.Targets {
		key := target.OS + "-" + target.Arch
		if _, exists := names[key]; exists {
			return nil, refuse(profileInvalidCode)
		}
		names[key] = p.Binary + "-" + version + "-" + key + ".tar.gz"
	}
	return names, nil
}

func requiredEvidence(names map[string]string) map[string]bool {
	want := map[string]bool{inventoryFilename: true}
	for _, name := range names {
		want[name+".cdx.json"] = true
	}
	return want
}

func validateIndex(index releaseIndex, p releaseProfile) error {
	if index.Schema != indexSchema {
		return refuse(indexUnsupportedCode)
	}
	names, err := expectedNames(p, index.Release.Tag)
	if err != nil {
		return err
	}
	if err = validateSubjects(index.Subjects, names, p); err != nil {
		return err
	}
	return validateEvidenceDeclarations(index.Evidence, names)
}

func validateSubjects(subjects []subject, names map[string]string, p releaseProfile) error {
	if len(subjects) != len(names) {
		return refuse("admission-subject-cardinality")
	}
	seen := map[string]bool{}
	for _, record := range subjects {
		if seen[record.Role] || names[record.Role] == "" {
			return refuse("admission-subject-cardinality")
		}
		seen[record.Role] = true
		if err := validateSubject(record, names[record.Role], p); err != nil {
			return err
		}
	}
	return nil
}

func validateSubject(record subject, name string, p releaseProfile) error {
	if !validAsset(record.File) {
		return refuse(indexUnsupportedCode)
	}
	if record.File.Filename != name {
		return refuse("admission-subject-version-mismatch")
	}
	if record.Role != sourceRole && (record.Executable == nil || !validAsset(*record.Executable) || record.Executable.Filename != p.Binary) {
		return refuse(indexUnsupportedCode)
	}
	if record.Role == sourceRole && record.Executable != nil {
		return refuse(indexUnsupportedCode)
	}
	return nil
}

func validateEvidenceDeclarations(records []asset, names map[string]string) error {
	seen := map[string]bool{}

	for _, record := range records {
		if !validAsset(record) || seen[record.Filename] || record.Filename == indexFilename {
			return refuse(indexUnsupportedCode)
		}
		seen[record.Filename] = true
	}
	for name := range requiredEvidence(names) {
		if !seen[name] {
			return refuse("admission-required-evidence-missing")
		}
	}
	if len(seen) != len(requiredEvidence(names)) {
		return refuse("admission-unexpected-evidence")
	}
	return nil
}

func validAsset(record asset) bool {
	return safeName(record.Filename) && record.Size >= 0 && record.Size <= artifactLimit && digestPattern.MatchString(record.SHA256)
}

func exactDirectory(root *os.Root, want map[string]bool, code string) error {
	file, err := root.Open(".")
	if err != nil {
		return refuse(code)
	}
	defer func() { _ = file.Close() }()
	entries, err := file.ReadDir(len(want) + 1)
	if err != nil || len(entries) != len(want) {
		return refuse(code)
	}
	for _, entry := range entries {
		if !want[entry.Name()] || !entry.Type().IsRegular() {
			return refuse(code)
		}
	}
	return nil
}

func matchAsset(root *os.Root, record asset, missing, mismatch string) error {
	actual, err := fileIdentity(root, record.Filename)
	if err != nil {
		return refuse(missing)
	}
	if actual != record {
		return refuse(mismatch)
	}
	return nil
}
