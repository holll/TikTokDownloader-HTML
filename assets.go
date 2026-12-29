package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io/fs"
	"strings"
)

const assetHashLength = 8

type embeddedAsset struct {
	data        []byte
	url         string
	contentType string
}

type assetManifest struct {
	bySource map[string]embeddedAsset
	byHashed map[string]embeddedAsset
}

// buildAssetManifest computes cache-busting names from the bytes embedded in
// the binary. Keeping the source files readable while deriving URLs at runtime
// avoids duplicated hashed copies and guarantees that a changed asset gets a
// different URL in the HTML response.
func buildAssetManifest() assetManifest {
	manifest := assetManifest{
		bySource: make(map[string]embeddedAsset),
		byHashed: make(map[string]embeddedAsset),
	}
	for _, spec := range []struct {
		dir         string
		contentType string
	}{
		{dir: "css", contentType: "text/css; charset=utf-8"},
		{dir: "js", contentType: "application/javascript; charset=utf-8"},
	} {
		entries, err := fs.ReadDir(webFS, "web/"+spec.dir)
		if err != nil {
			panic(fmt.Sprintf("read embedded %s assets: %v", spec.dir, err))
		}
		for _, entry := range entries {
			if entry.IsDir() {
				continue
			}
			sourceKey := spec.dir + "/" + entry.Name()
			data, err := fs.ReadFile(webFS, "web/"+sourceKey)
			if err != nil {
				panic(fmt.Sprintf("read embedded asset %s: %v", sourceKey, err))
			}
			checksum := sha256.Sum256(data)
			hash := hex.EncodeToString(checksum[:])[:assetHashLength]
			name := entry.Name()
			dot := strings.LastIndexByte(name, '.')
			if dot <= 0 || dot == len(name)-1 {
				continue
			}
			base, ext := name[:dot], name[dot+1:]
			hashedName := base + "." + hash + "." + ext
			asset := embeddedAsset{
				data:        data,
				url:         "/" + spec.dir + "/" + hashedName,
				contentType: spec.contentType,
			}
			manifest.bySource[sourceKey] = asset
			manifest.byHashed[spec.dir+"/"+hashedName] = asset
		}
	}
	return manifest
}

func renderEmbeddedPage(name string, manifest assetManifest) ([]byte, error) {
	data, err := fs.ReadFile(webFS, "web/"+name)
	if err != nil {
		return nil, err
	}
	for sourceKey, asset := range manifest.bySource {
		oldDoubleQuoted := []byte(`"/` + sourceKey + `"`)
		newDoubleQuoted := []byte(`"` + asset.url + `"`)
		data = bytes.ReplaceAll(data, oldDoubleQuoted, newDoubleQuoted)
		oldSingleQuoted := []byte(`'/` + sourceKey + `'`)
		newSingleQuoted := []byte(`'` + asset.url + `'`)
		data = bytes.ReplaceAll(data, oldSingleQuoted, newSingleQuoted)
	}
	return data, nil
}

func addReelDebugScript(data []byte, manifest assetManifest) []byte {
	const end = "</body>"
	asset := manifest.bySource["js/reel-debug.js"]
	return bytes.Replace(data, []byte(end), []byte(`<script defer src="`+asset.url+`"></script>`+"\n"+end), 1)
}
