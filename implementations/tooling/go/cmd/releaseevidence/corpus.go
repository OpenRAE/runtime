package main

import (
	"archive/zip"
	"bytes"
	"encoding/hex"
	"io"
	"io/fs"
	"slices"
	"strings"

	"github.com/OpenRAE/rae/implementations/go/base/ingress"
)

const (
	corpusInvalidCode    = "release-corpus-invalid"
	contractMismatchCode = "release-contract-mismatch"
)

func zipMember(file *zip.File, limit int64) ([]byte, error) {
	if !file.Mode().IsRegular() || file.UncompressedSize64 > uint64(max(limit, 0)) {
		return nil, refuse(corpusInvalidCode)
	}
	r, err := file.Open()
	if err != nil {
		return nil, refuse(corpusInvalidCode)
	}
	defer func() { _ = r.Close() }()
	data, err := io.ReadAll(io.LimitReader(r, limit+1))
	if err != nil || int64(len(data)) > limit {
		return nil, refuse(corpusInvalidCode)
	}
	return data, nil
}
func checkCorpus(r *zip.Reader, prefix string, p sdlIdentity) error {
	pieces := []*zip.File{}
	seen := map[string]bool{}
	for _, f := range r.File {
		if strings.HasPrefix(f.Name, prefix+"internal/contract/corpus/data/") {
			if seen[f.Name] || !fs.ValidPath(f.Name) {
				return refuse(corpusInvalidCode)
			}
			seen[f.Name] = true
			pieces = append(pieces, f)
		}
	}
	if len(pieces) == 0 || len(pieces) > 64 {
		return refuse(corpusInvalidCode)
	}
	slices.SortFunc(pieces, func(a, b *zip.File) int { return strings.Compare(a.Name, b.Name) })
	data, err := decodePieces(pieces)
	if err != nil {
		return err
	}
	if digestBytes(data) != p.CorpusSHA256 {
		return refuse("release-corpus-mismatch")
	}
	corpus, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil || len(corpus.File) == 0 || len(corpus.File) > 16384 {
		return refuse(corpusInvalidCode)
	}
	return checkContract(corpus, p)
}
func checkContract(r *zip.Reader, p sdlIdentity) error {
	publication, schema, err := contractMembers(r, p)
	if err != nil {
		return err
	}
	if len(schema) == 0 || len(publication) == 0 || digestBytes(schema) != p.SchemaSHA256 {
		return refuse(contractMismatchCode)
	}
	// The publication path is relative to the RAE repository. The ZIP omits contracts/.
	var entry struct {
		ContractID string `json:"contract_id"`
		SchemaPath string `json:"schema_path"`
		Stability  string `json:"stability"`
	}
	if _, parseErr := ingress.Parse(publication, ingress.Limits{MaxBytes: evidenceLimit, MaxDepth: 512}, ingress.Object); parseErr != nil {
		return refuse(contractMismatchCode)
	}
	if decodeDocument(publication, &entry) != nil || entry.ContractID != p.ContractID || entry.SchemaPath != "contracts/"+p.SchemaPath {
		return refuse(contractMismatchCode)
	}
	return nil
}

func decodePieces(pieces []*zip.File) ([]byte, error) {
	var data bytes.Buffer
	for _, f := range pieces {
		piece, err := zipMember(f, 262145)
		if err != nil {
			return nil, err
		}
		piece = bytes.TrimSuffix(piece, []byte("\n"))
		if len(piece) > 262144 {
			return nil, refuse(corpusInvalidCode)
		}
		decoded, err := hex.DecodeString(string(piece))
		if err != nil {
			return nil, refuse(corpusInvalidCode)
		}
		_, _ = data.Write(decoded)
	}
	return data.Bytes(), nil
}

func contractMembers(r *zip.Reader, p sdlIdentity) ([]byte, []byte, error) {
	seen := map[string]bool{}
	var publication, schema []byte
	for _, f := range r.File {
		if !fs.ValidPath(f.Name) || seen[f.Name] || !f.Mode().IsRegular() {
			return nil, nil, refuse(corpusInvalidCode)
		}
		seen[f.Name] = true
		if f.Name == "schema-publication/entries/"+p.ContractID+".json" || f.Name == p.SchemaPath {
			data, err := zipMember(f, evidenceLimit)
			if err != nil {
				return nil, nil, err
			}
			if f.Name == p.SchemaPath {
				schema = data
			} else {
				publication = data
			}
		}
	}
	return publication, schema, nil
}
