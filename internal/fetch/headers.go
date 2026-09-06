package fetch

import "net/http"

// A crawler that announces itself as Go's default client is refused by the bot filtering in
// front of a good share of real sites, so requests carry what a browser would. The version
// numbers are pinned together deliberately: a Chrome User-Agent with mismatched client hints
// is a worse signal than either alone.
const (
	userAgent   = "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/141.0.0.0 Safari/537.36"
	acceptHTML  = "text/html,application/xhtml+xml,application/xml;q=0.9,image/avif,image/webp,image/apng,*/*;q=0.8"
	clientHints = `"Chromium";v="141", "Google Chrome";v="141", "Not?A_Brand";v="24"`
)

// setHeaders makes the request look like a top-level browser navigation. Accept-Encoding is
// deliberately absent: net/http adds gzip and decompresses transparently only when it set the
// header itself, so setting it here would hand the parser a compressed body and find no links.
func setHeaders(req *http.Request) {
	h := req.Header
	h.Set("User-Agent", userAgent)
	h.Set("Accept", acceptHTML)
	h.Set("Accept-Language", "en-GB,en;q=0.9")
	h.Set("Upgrade-Insecure-Requests", "1")
	h.Set("Sec-Fetch-Dest", "document")
	h.Set("Sec-Fetch-Mode", "navigate")
	h.Set("Sec-Fetch-Site", "none")
	h.Set("Sec-Fetch-User", "?1")
	h.Set("Sec-Ch-Ua", clientHints)
	h.Set("Sec-Ch-Ua-Mobile", "?0")
	h.Set("Sec-Ch-Ua-Platform", `"Windows"`)
}
