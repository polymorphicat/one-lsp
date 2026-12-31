package checkout

import (
	"net/http"
	"net/url"
	"os"
)

func Lookup(id string) (*http.Response, error) {
	endpoint := os.Getenv("CATALOG_URL") + "/items/" + url.PathEscape(id)
	// one-lsp:rpc GET /items/{id} via env:CATALOG_URL
	return http.Get(endpoint)
}
