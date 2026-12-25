package api

import (
	"cmp"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/audichuang/aghub/go/internal/jsonc"
)

func init() {
	handle("GET /skills-market/search", searchMarket)
}

type marketSkill struct {
	Name     string  `json:"name"`
	Slug     string  `json:"slug"`
	Source   string  `json:"source"`
	Installs uint64  `json:"installs"`
	Author   *string `json:"author"`
}

var (
	searchResponseType = defaulted("SearchResponse", field("skills", &jsonc.Type{Kind: jsonc.List,
		Elem: object("SkillSearchResult", field("id", jsonString), field("skillId", optString),
			field("name", jsonString), field("installs", optU64), field("source", optString))}))

	marketClient = &http.Client{Timeout: 30 * time.Second}
)

// marketLimit bounds an answer the server holds in memory.
const marketLimit = 8 << 20

// formEncode is application/x-www-form-urlencoded as the url crate writes it.
func formEncode(s string) string {
	var out strings.Builder
	for _, c := range []byte(s) {
		switch {
		case c == ' ':
			out.WriteByte('+')
		case c|0x20 >= 'a' && c|0x20 <= 'z', c >= '0' && c <= '9', strings.IndexByte("*-._", c) >= 0:
			out.WriteByte(c)
		default:
			out.WriteString("%" + strings.ToUpper(strconv.FormatUint(uint64(c)|0x100, 16)[1:]))
		}
	}
	return out.String()
}

func searchFailed(message string) error {
	return fail(http.StatusBadGateway, "MARKET_SEARCH_ERROR", message)
}

func searchMarket(r *request) (any, error) {
	q, ok := r.param("q")
	if !ok {
		return nil, statusError(http.StatusUnprocessableEntity)
	}
	if source := r.optional("source"); source != nil && *source != "skills-sh" {
		return nil, fail(http.StatusBadRequest, "UNKNOWN_MARKET_SOURCE", "unknown market source: "+*source)
	}
	url := r.server.cfg.MarketBaseURL + "search?q=" + formEncode(q)
	if v := r.optional("limit"); v != nil {
		// An unreadable limit is as good as none.
		if n, err := strconv.ParseUint(strings.TrimPrefix(*v, "+"), 10, strconv.IntSize); err == nil {
			url += "&limit=" + strconv.FormatUint(n, 10)
		}
	}
	req, err := http.NewRequestWithContext(r.Context(), http.MethodGet, url, nil)
	if err != nil {
		return nil, fail(http.StatusInternalServerError, "MARKET_CLIENT_ERROR", "HTTP request failed: builder error")
	}
	req.Header.Set("Accept", "*/*")
	response, err := marketClient.Do(req)
	if err != nil {
		return nil, searchFailed("HTTP request failed: error sending request for url (" + url + ")")
	}
	defer response.Body.Close()
	body, err := io.ReadAll(io.LimitReader(response.Body, marketLimit))
	if response.StatusCode < 200 || response.StatusCode > 299 {
		reason := cmp.Or(http.StatusText(response.StatusCode), "<unknown status code>")
		return nil, searchFailed("API error: " + strconv.Itoa(response.StatusCode) + " " + reason + " - " + strings.ToValidUTF8(string(body), "\uFFFD"))
	}
	undecodable := searchFailed("HTTP request failed: error decoding response body")
	if err != nil {
		return nil, undecodable
	}
	found, err := decodeJSON(body, searchResponseType)
	if err != nil {
		return nil, undecodable
	}
	list, _ := found.Get("skills")
	skills, _ := list.([]any)
	out := []marketSkill{}
	for _, v := range skills {
		o, ok := v.(*jsonc.Object)
		if !ok {
			return nil, undecodable
		}
		// These have a default, which a null does not take.
		for _, name := range []string{"skillId", "installs", "source"} {
			if v, ok := o.Get(name); ok && v == nil {
				return nil, undecodable
			}
		}
		s := marketSkill{Name: str(o, "name"), Slug: cmp.Or(str(o, "skillId"), str(o, "id")), Source: str(o, "source")}
		if n := u64Ptr(o, "installs"); n != nil {
			s.Installs = *n
		}
		if rest, ok := strings.CutPrefix(s.Source, "github/"); ok {
			author, _, _ := strings.Cut(rest, "/")
			s.Author = &author
		}
		out = append(out, s)
	}
	slices.SortStableFunc(out, func(a, b marketSkill) int { return cmp.Compare(b.Installs, a.Installs) })
	return out, nil
}
