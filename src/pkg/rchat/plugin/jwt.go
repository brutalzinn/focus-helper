package plugin

import "net/http"

// jwksStore holds RChat's public keys. Fetching and verification are not
// implemented yet.
type jwksStore struct {
	url  string
	http *http.Client
}

func newJWKSStore(baseURL string, client *http.Client) *jwksStore {
	return &jwksStore{url: baseURL, http: client}
}
