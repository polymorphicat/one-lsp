package checkout

import (
	"net/http"
	"net/url"
	"os"
)

func Lookup(id string) (*http.Response, error) {
	endpoint := os.Getenv("CATALOG_URL") + "/items/" + url.PathEscape(id)
	return http.Get(endpoint)
}
