package updates

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
	"time"
)

// DefaultURL is where the published versions are listed. CODICE_UPDATE_URL points it at another repository (a fork publishes its own).
const DefaultURL = "https://api.github.com/repos/ocnaibill/codice"

const (
	ManifestAsset = "codice-release.json"
	ComposeAsset  = "docker-compose.full.yml"
	maxAnswer     = 4 << 20
)

// Release is one published version, as the interface shows it.
type Release struct {
	Version     string    `json:"version"`
	PublishedAt time.Time `json:"publishedAt"`
	Notes       string    `json:"notes"`
	URL         string    `json:"url"`
	assets      map[string]string
}

// Manifest is what a version is made of (codice-release.json): the images by digest, so that what runs is what was tested.
type Manifest struct {
	Version       string            `json:"version"`
	SchemaVersion int64             `json:"schemaVersion"`
	Images        map[string]string `json:"images"`
}

// Source reads the published versions. The request says nothing of this instance: no version, no address, no identifier.
type Source struct {
	URL    string
	Client *http.Client
}

func (s Source) get(ctx context.Context, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "Codice")
	client := s.Client
	if client == nil {
		client = &http.Client{Timeout: 20 * time.Second}
	}
	res, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("the list of versions answered %d", res.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(res.Body, maxAnswer+1))
	if err == nil && len(body) > maxAnswer {
		err = errors.New("the answer is too big")
	}
	return body, err
}

// Releases lists the published versions, the newest first. Drafts, previews and tags that are not versions are not in it.
func (s Source) Releases(ctx context.Context) ([]Release, error) {
	base := s.URL
	if base == "" {
		base = DefaultURL
	}
	body, err := s.get(ctx, strings.TrimRight(base, "/")+"/releases?per_page=50")
	if err != nil {
		return nil, err
	}
	var raw []struct {
		Tag         string    `json:"tag_name"`
		Draft       bool      `json:"draft"`
		Prerelease  bool      `json:"prerelease"`
		PublishedAt time.Time `json:"published_at"`
		Body        string    `json:"body"`
		URL         string    `json:"html_url"`
		Assets      []struct {
			Name string `json:"name"`
			URL  string `json:"browser_download_url"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(body, &raw); err != nil {
		return nil, fmt.Errorf("the list of versions is not what was expected: %w", err)
	}
	var out []Release
	for _, r := range raw {
		v, ok := Parse(strings.TrimPrefix(r.Tag, "v"))
		if !ok || r.Draft || r.Prerelease {
			continue
		}
		rel := Release{Version: v.String(), PublishedAt: r.PublishedAt, Notes: strings.TrimSpace(r.Body), URL: r.URL, assets: map[string]string{}}
		for _, a := range r.Assets {
			rel.assets[a.Name] = a.URL
		}
		out = append(out, rel)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, _ := Parse(out[i].Version)
		b, _ := Parse(out[j].Version)
		return a.Newer(b)
	})
	return out, nil
}

// Asset downloads one of the files published with a version.
func (s Source) Asset(ctx context.Context, r Release, name string) ([]byte, error) {
	url, ok := r.assets[name]
	if !ok {
		return nil, fmt.Errorf("version %s has no %s", r.Version, name)
	}
	return s.get(ctx, url)
}

// Manifest downloads and checks what a version is made of.
func (s Source) Manifest(ctx context.Context, r Release) (Manifest, error) {
	var m Manifest
	body, err := s.Asset(ctx, r, ManifestAsset)
	if err != nil {
		return m, err
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return m, fmt.Errorf("%s of version %s cannot be read: %w", ManifestAsset, r.Version, err)
	}
	if m.Version != r.Version || len(m.Images) == 0 {
		return m, fmt.Errorf("%s of version %s is not about it", ManifestAsset, r.Version)
	}
	for name, image := range m.Images {
		if !strings.Contains(image, "@sha256:") {
			return m, fmt.Errorf("the image %s of version %s has no digest", name, r.Version)
		}
	}
	return m, nil
}

// After keeps the versions that come after current, the newest first.
func After(list []Release, current string) []Release {
	now, ok := Parse(current)
	out := []Release{}
	for _, r := range list {
		if v, good := Parse(r.Version); good && (!ok || v.Newer(now)) {
			out = append(out, r)
		}
	}
	return out
}
