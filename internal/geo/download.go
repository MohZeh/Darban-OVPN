package geo

import (
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"
)

// maxBytes is the largest list taken; a bigger one is not a list of addresses.
const maxBytes = 5 * 1024 * 1024

// timeout bounds a whole download.
const timeout = 2 * time.Minute

// download returns the text of a list. The source is a folder as a URL, ending in /: https and http as the lists
// come, file for the tests of the manager. A failed or partial download is an error, and so is a list that is
// larger than maxBytes or is not plain ASCII; none of them is ever used.
func download(source, name string) (string, error) {
	location := source + name
	u, err := url.Parse(location)
	if err != nil {
		return "", err
	}
	var data []byte
	switch u.Scheme {
	case "http", "https":
		client := &http.Client{Timeout: timeout}
		response, err := client.Get(location)
		if err != nil {
			return "", err
		}
		defer response.Body.Close()
		if response.StatusCode != http.StatusOK {
			return "", fmt.Errorf("HTTP %d", response.StatusCode)
		}
		data, err = io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
		if err != nil {
			return "", err
		}
	case "file":
		file, err := os.Open(u.Path)
		if err != nil {
			return "", err
		}
		defer file.Close()
		data, err = io.ReadAll(io.LimitReader(file, maxBytes+1))
		if err != nil {
			return "", err
		}
	default:
		return "", fmt.Errorf("unsupported source %q", source)
	}
	if len(data) > maxBytes {
		return "", refuse("%s is larger than %d bytes", location, maxBytes)
	}
	for _, c := range data {
		if c >= 0x80 {
			return "", refuse("%s is not a plain list of addresses", location)
		}
	}
	return string(data), nil
}
