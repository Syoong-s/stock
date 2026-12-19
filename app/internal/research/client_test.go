package research

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
)

const factJSON = `{"symbol":"sz000001","summary":"公司公告","catalyst":"新增需求","riskNote":"成本上涨","uncertainty":"预测不确定","invalidation":"交付延期","companyView":"公司情况","groupView":"集团情况","industryView":"行业动态","marketView":"市场环境","company":0.3,"group":0.1,"industry":0.6,"market":-0.1,"risk":0.2,"confidence":0.8,"surprise":0.1,"pricedIn":0.4,"validHours":8}`
const testLink = "https://news.example.org/post"

var dash = Config{"dashscope", DashScopeBase, "qwen-plus"}
var openAI = Config{"openai", OpenAIBase, "gpt-5.4-mini"}

// fixture builds a credential-free, byte-comparable weekly attachment.
func fixture(t *testing.T, c Config) Request {
	t.Helper()
	now := time.Date(2026, 12, 18, 14, 30, 0, 0, market.Beijing)
	q := market.Quote{Symbol: "sz000001", Name: "示例银行", At: now, Previous: 20, Bar: market.Bar{Date: "2026-12-18", Open: 20, High: 21, Low: 20, Close: 21, Volume: 200}}
	w := market.MakeWeek(now, q, market.History{}, nil, nil)
	b, err := json.Marshal(w)
	if err != nil {
		t.Fatal(err)
	}
	r, err := Prepare(c, q.Symbol, b, now)
	if err != nil || r.Data != string(b) || len(r.Digest) != 64 || r.Reference != 21 {
		t.Fatal(err)
	}
	for _, word := range []string{"实际使用", "联网搜索", "集团", "行业", "计价", "市场", "预期", "sz000001", "2026-12-18", "2026-12-21 收盘", "21.00 元", "不可信", "surprise", "pricedIn"} {
		if !strings.Contains(r.Prompt, word) {
			t.Fatalf("missing prompt term %q", word)
		}
	}
	return r
}

// TestStrictFields rejects plausible-looking malformed outputs, missing
// values, nulls, unknown keys and wrong-ticker answers.
func TestStrictFields(t *testing.T) {
	good, err := parseFindings(factJSON, "sz000001")
	if err != nil || good.Confidence != .8 || good.PricedIn != .4 || good.ValidHours != 8 {
		t.Fatal(err, good)
	}
	for _, bad := range []string{
		"{}", factJSON + factJSON, "前缀 " + factJSON, strings.Replace(factJSON, "sz000001", "sh600519", 1),
		strings.Replace(factJSON, "0.8", "null", 1), strings.Replace(factJSON, "0.8", "\"0.8\"", 1),
		strings.Replace(factJSON, "0.3", "-1.01", 1), strings.Replace(factJSON, "0.4", "2", 1),
		strings.Replace(factJSON, "0.2", "NaN", 1), strings.Replace(factJSON, `"validHours":8`, `"validHours":0`, 1),
		strings.Replace(factJSON, `"validHours":8`, `"validHours":1.5`, 1),
		strings.Replace(factJSON, `"company":0.3,`, "", 1),
		strings.Replace(factJSON, "{", `{"risk":0.1,`, 1), strings.Replace(factJSON, "{", `{"extra":0,`, 1),
		strings.Replace(factJSON, "公司公告", "", 1), strings.Replace(factJSON, "成本上涨", strings.Repeat("x", 501), 1),
	} {
		if _, err := parseFindings(bad, "sz000001"); err == nil {
			t.Fatalf("accepted %s", bad)
		}
	}
}

// transport inspects the final outgoing HTTP bytes without contacting a vendor.
type transport func(*http.Request) (*http.Response, error)

// RoundTrip invokes the deterministic test transport.
func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// response wraps a mock provider response with a closable body.
func response(status int, b string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(b))}
}

// TestDashScope verifies thinking-mode SSE, source extraction, and preservation
// of the exact JSON file. Provider reasoning fragments are never parsed as facts.
func TestDashScope(t *testing.T) {
	r := fixture(t, dash)
	client := NewClient()
	calls := 0
	client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.String() != dash.Endpoint() || req.Header.Get("X-DashScope-SSE") != "enable" || req.Header.Get("Authorization") != "Bearer test-only" {
			t.Fatal(req.URL)
		}
		body, err := io.ReadAll(req.Body)
		if err != nil || bytes.Contains(body, []byte("test-only")) {
			t.Fatal("credential in body")
		}
		var sent struct {
			Input      struct{ Messages []struct{ Content string } }
			Parameters map[string]any
		}
		if json.Unmarshal(body, &sent) != nil || sent.Input.Messages[0].Content != r.Prompt ||
			!strings.HasSuffix(sent.Input.Messages[1].Content, r.Data) {
			t.Fatal("attachment or prompt mismatch")
		}
		p := sent.Parameters
		opts := p["search_options"].(map[string]any)
		if p["enable_search"] != true || p["enable_thinking"] != true || p["incremental_output"] != true ||
			p["response_format"] != nil || opts["forced_search"] != true || opts["enable_source"] != true {
			t.Fatal(p)
		}
		stream := "event:result\ndata: " + `{"output":{"search_info":{"search_results":[{"url":"https://news.example.org/post","title":"示例"}]},"choices":[{"message":{"content":"","reasoning_content":"not returned"},"finish_reason":"null"}]}}` + "\n\n"
		for i, chunk := range []string{factJSON[:18], factJSON[18:]} {
			encoded, _ := json.Marshal(chunk)
			stream += fmt.Sprintf("data: "+`{"output":{"choices":[{"finish_reason":%q,"message":{"content":%s}}]}}`+"\n\n", []string{"null", "stop"}[i], encoded)
		}
		return response(200, stream), nil
	})
	f, s, err := client.Run(t.Context(), r, "test-only")
	if err != nil || len(s) != 1 || s[0].URL != testLink || f.Company != .3 || calls != 1 {
		t.Fatal(f, s, err)
	}
	if _, err := assembleStream([]byte("data: {}\n")); err == nil {
		t.Error("accepted truncated stream")
	}
}

// openEnvelope supplies structured Responses API metadata and source records.
func openEnvelope(status, action string) string {
	encoded, _ := json.Marshal(factJSON)
	return fmt.Sprintf(`{"status":%q,"output":[{"type":"web_search_call","status":"completed","action":{"type":%q,"sources":[{"url":"https://news.example.org/post"},{"url":"file:///c:/bad"},{"url":"https://www.example.com/news"}]}},{"type":"message","content":[{"type":"output_text","text":%s,"annotations":[{"type":"url_citation","title":"公告","url":"https://news.example.org/post"}]}]}]}`, status, action, encoded)
}

// TestResponses verifies a true input_file attachment, store=false, search
// enforcement and exact file round-trip through standard base64.
func TestResponses(t *testing.T) {
	r := fixture(t, openAI)
	client := NewClient()
	client.HTTP.Transport = transport(func(req *http.Request) (*http.Response, error) {
		var sent map[string]any
		if err := json.NewDecoder(req.Body).Decode(&sent); err != nil {
			t.Fatal(err)
		}
		if req.URL.String() != openAI.Endpoint() || sent["store"] != false || sent["tool_choice"] != "required" || sent["instructions"] != r.Prompt || sent["reasoning"].(map[string]any)["effort"] != "high" {
			t.Fatal("unexpected envelope")
		}
		input := sent["input"].([]any)[0].(map[string]any)["content"].([]any)[1].(map[string]any)
		if input["type"] != "input_file" || input["filename"] != "week.json" {
			t.Fatal("missing input_file")
		}
		encoded := strings.TrimPrefix(input["file_data"].(string), "data:application/json;base64,")
		file, err := base64.StdEncoding.DecodeString(encoded)
		if err != nil || string(file) != r.Data {
			t.Fatal("base64 altered the file")
		}
		return response(200, openEnvelope("completed", "search")), nil
	})
	f, s, err := client.Run(t.Context(), r, "my-test")
	if err != nil || len(s) != 2 || s[0].Title != "公告" || f.Market != -.1 {
		t.Fatal(f, s, err)
	}
}

// TestRejectUnverified covers unsupported gateways and invented citations.
func TestRejectUnverified(t *testing.T) {
	for _, body := range []string{openEnvelope("incomplete", "search"), openEnvelope("completed", "open_page"), `{"status":"completed","output":[{"type":"message","content":[{"type":"output_text","text":"已搜索 https://example.org/"}]}]}`, `{"status":"completed","output":[{"type":"web_search_call","status":"completed","action":{"type":"search"}},{"type":"message","content":[{"type":"refusal"}]}]}`} {
		if _, _, err := unpack("openai", []byte(body)); err == nil {
			t.Fatal("unverified response")
		}
	}
	if _, _, err := unpack("dashscope", []byte(`{"output":{"choices":[{"message":{"content":"已搜索"},"finish_reason":"stop"}]}}`)); err == nil {
		t.Fatal("accepted empty provider search metadata")
	}
}

// TestEndpointsAndErrors prevents key forwarding through redirects and
// echoing remote API error text to logs, toasts or disk.
func TestEndpointsAndErrors(t *testing.T) {
	for _, s := range []string{"javascript:alert(1)", "file:///C:/test", "https://user@host.com/", "http://127.0.0.1", "https://10.0.0.5", "http://localhost/", "https://example.org/\ncmd", "https://127.1", "http://example.com:88888", "http://example..net", "https://www.localhost."} {
		if PublicURL(s) {
			t.Errorf("accepted %q", s)
		}
	}
	c := openAI
	c.BaseURL = "https://other.example.org/v1"
	if c.Validate() == nil {
		t.Fatal("official hostname override")
	}
	c.Provider = "custom"
	if c.Validate() != nil {
		t.Fatal("rejected compatible HTTPS endpoint")
	}
	r := fixture(t, openAI)
	client := NewClient()
	for _, status := range []int{401, 403, 429, 400, 404, 500, 307} {
		calls := 0
		client.HTTP.Transport = transport(func(*http.Request) (*http.Response, error) {
			calls++
			res := response(status, "DO-NOT-ECHO")
			res.Header = http.Header{"Location": []string{"https://other.example.org/"}}
			return res, nil
		})
		_, _, err := client.Run(context.Background(), r, "DO-NOT-ECHO")
		if err == nil || strings.Contains(err.Error(), "DO-NOT-ECHO") || calls != 1 {
			t.Fatal(err, calls)
		}
	}
}

// TestExpiryAndDiversity checks stricter local TTLs and subdomain duplicates.
func TestExpiryAndDiversity(t *testing.T) {
	now := time.Now()
	r := Report{Config: dash, Created: now, Expires: now.Add(4 * time.Hour), Sources: []Source{{URL: "https://news.example.com/a"}, {URL: "https://m.example.com/b"}}}
	if r.Remaining(now.Add(2*time.Hour), dash, 24) != .5 || r.Remaining(now.Add(time.Hour), dash, 1) != 0 || r.Remaining(now, openAI, 1) != 0 || r.Remaining(now.Add(-1*time.Minute), dash, 4) != 0 || r.SourceWeight() != .5 {
		t.Fatal("expiry or evidence isolation failed")
	}
	r.Sources = append(r.Sources, Source{URL: "https://www.example.org/"})
	if r.SourceWeight() != 1 {
		t.Error("missed second independent domain")
	}
}
