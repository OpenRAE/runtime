package main

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func reviewedProfile(t *testing.T) releaseProfile {
	t.Helper()
	root, err := openDirectory(repositoryFixtureRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = root.Close() }()
	p, err := loadProfile(root)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func repositoryFixtureRoot(t *testing.T) string {
	t.Helper()
	if root := os.Getenv("RAES_RELEASE_TEST_REPO_ROOT"); root != "" {
		if !filepath.IsAbs(root) {
			t.Fatal("repository fixture root must be absolute")
		}
		return root
	}
	root, err := filepath.Abs("../../../../..")
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func TestRuntimeRepositoryFixturesOutsideCheckout(t *testing.T) {
	root := repositoryFixtureRoot(t)
	t.Setenv("RAES_RELEASE_TEST_REPO_ROOT", root)
	t.Chdir(t.TempDir())
	profile := reviewedProfile(t)
	if profile.Repository != runtimeRepository {
		t.Fatalf("repository=%q want=%q", profile.Repository, runtimeRepository)
	}
}
func TestNativeReviewedReleaseProfile(t *testing.T) {
	p := reviewedProfile(t)
	if p.Binary != "raes" || p.SDL.ContractID != "sdl-authoring-input-v1" {
		t.Fatalf("profile=%v", p)
	}
	for _, tag := range []string{"implementations/go/v0.1.0", "implementations/go/v1.20.3"} {
		if _, checkErr := releaseVersion(tag, p); checkErr != nil {
			t.Fatal(checkErr)
		}
	}
}
func TestRuntimeBadInput(t *testing.T) {
	p := reviewedProfile(t)
	for _, tag := range []string{"v0.1.0", "implementations/go/v2.0.0", "implementations/go/v01.0.0", "implementations/go/v0.1.0-dev", "implementations/go/v0.1.0;echo bad", "--help", strings.Repeat("a", 200)} {
		if _, err := releaseVersion(tag, p); failureCode(err) != "admission-release-tag-malformed" {
			t.Fatalf("tag %q: %v", tag, err)
		}
	}
	data, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	for _, bad := range []string{string(data[:len(data)-1]) + `,"binary":"raes"}`, string(data[:len(data)-1]) + `,"unknown":true}`, strings.Replace(string(data), `"amd64"`, `"arm64"`, 1), strings.Replace(string(data), `"raes"`, `"--help"`, 1), `{`, strings.Repeat(" ", evidenceLimit+1)} {
		dir := t.TempDir()
		writeFixture(t, filepath.Join(dir, profilePath), []byte(bad))
		root, err := os.OpenRoot(dir)
		if err != nil {
			t.Fatal(err)
		}
		_, err = loadProfile(root)
		_ = root.Close()
		if failureCode(err) != profileInvalidCode {
			t.Fatal("wrong profile refusal", err)
		}
	}
}

func TestRuntimeTagLengthBoundaries(t *testing.T) {
	t.Parallel()
	profile := reviewedProfile(t)
	for _, length := range []int{127, 128, 129} {
		version := "v1.0." + strings.Repeat("1", length-5)
		got, err := releaseVersion(profile.TagPrefix+version, profile)
		if length <= 128 {
			if err != nil || got != version[1:] {
				t.Fatal(length, got, err)
			}
		} else if failureCode(err) != "admission-release-tag-malformed" {
			t.Fatal(length, err)
		}
	}
}

func TestRuntimeModuleSumBoundaries(t *testing.T) {
	t.Parallel()
	for _, size := range []int{31, 32, 33} {
		sum := "h1:" + base64.StdEncoding.EncodeToString(make([]byte, size))
		if validSum(sum) != (size == 32) {
			t.Fatal("sum size", size)
		}
		if validSum(sum + "\n") {
			t.Fatal("non-canonical sum accepted", size)
		}
	}
}
