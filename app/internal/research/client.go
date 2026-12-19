package research

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

type Client struct{ HTTP *http.Client }

// NewClient disables redirects so credentials cannot follow a changed endpoint.
func NewClient() *Client {
	return &Client{HTTP: &http.Client{Timeout: 300 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}}
}

// schema keeps both provider contracts aligned with the local decoder.
func schema() map[string]any {
	props := map[string]any{}
	required := []string{}
	for _, name := range textFields {
		props[name] = map[string]any{"type": "string"}
		required = append(required, name)
	}
	for _, name := range numericFields {
		props[name] = map[string]any{"type": "number"}
		required = append(required, name)
	}
	props["validHours"] = map[string]any{"type": "integer"}
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

// payload uses native search metadata. DashScope accepts text-only messages
// for qwen-plus, so the entire JSON file is appended verbatim. Responses
// accepts the exact bytes as a base64 input_file, without a Files API upload.
func payload(r Request) ([]byte, error) {
	if r.Config.Provider == "dashscope" {
		return json.Marshal(map[string]any{
			"model": r.Config.Model,
			"input": map[string]any{"messages": []any{
				map[string]string{"role": "system", "content": r.Prompt},
				map[string]string{"role": "user", "content": "请立即联网检索后输出 JSON。以下是完整附件 week.json 的 UTF-8 内容。\n" + r.Data},
			}},
			"parameters": map[string]any{
				"result_format": "message", "enable_search": true, "enable_thinking": true, "incremental_output": true, "thinking_budget": 6144,
				"search_options": map[string]any{"forced_search": true, "enable_source": true, "search_strategy": "max"},
				"max_tokens":     10000,
			},
		})
	}
	return json.Marshal(map[string]any{
		"model": r.Config.Model, "store": false, "instructions": r.Prompt,
		"tools":       []any{map[string]any{"type": "web_search", "external_web_access": true}},
		"tool_choice": "required", "include": []string{"web_search_call.action.sources"},
		"max_tool_calls": 5, "max_output_tokens": 12000, "reasoning": map[string]string{"effort": "high"},
		"input": []any{map[string]any{"role": "user", "content": []any{
			map[string]string{"type": "input_text", "text": "请读取附件并实际联网搜索，核查后输出符合约定的 JSON。"},
			map[string]string{"type": "input_file", "filename": r.Filename, "file_data": "data:application/json;base64," + base64.StdEncoding.EncodeToString([]byte(r.Data))},
		}}},
		"text": map[string]any{"format": map[string]any{"type": "json_schema", "name": "market_research", "strict": true, "schema": schema()}},
	})
}

// providerError gives useful guidance without echoing request bodies or keys.
func providerError(status int) error {
	switch status {
	case 401, 403:
		return errors.New("AI 服务拒绝访问，请检查密钥、地域和模型权限")
	case 429:
		return errors.New("AI 服务限流或额度不足，请稍后再试")
	case 400, 404, 422:
		return errors.New("服务地址、模型或联网搜索参数不受支持，请检查 AI 设置")
	default:
		return fmt.Errorf("AI 服务暂不可用（HTTP %d），未自动重试", status)
	}
}

// Run performs a single paid request, with no automatic retries or hidden
// fallback to a model that cannot search.
func (c *Client) Run(ctx context.Context, r Request, key string) (Findings, []Source, error) {
	if err := r.Config.Validate(); err != nil {
		return Findings{}, nil, err
	}
	if key == "" || r.Config.Endpoint() != r.Endpoint || len(r.Data) > MaxAttachment {
		return Findings{}, nil, errors.New("密钥、附件或服务地址无效")
	}
	p, err := payload(r)
	if err != nil {
		return Findings{}, nil, errors.New("无法生成请求")
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, r.Endpoint, bytes.NewReader(p))
	if err != nil {
		return Findings{}, nil, errors.New("AI 地址无效")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+key)
	if r.Config.Provider == "dashscope" {
		req.Header.Set("X-DashScope-SSE", "enable")
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return Findings{}, nil, errors.New("AI 请求未完成，请检查网络或超时设置。服务端可能已计费")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Findings{}, nil, providerError(resp.StatusCode)
	}
	const limit = 4 << 20
	b, err := io.ReadAll(io.LimitReader(resp.Body, limit+1))
	if err != nil || len(b) > limit {
		return Findings{}, nil, errors.New("AI 回复不完整或超过 4 MiB")
	}
	if r.Config.Provider == "dashscope" && !json.Valid(b) {
		b, err = assembleStream(b)
		if err != nil {
			return Findings{}, nil, err
		}
	}
	raw, sources, err := unpack(r.Config.Provider, b)
	if err != nil {
		return Findings{}, nil, err
	}
	f, err := parseFindings(raw, r.Symbol)
	if err != nil {
		return Findings{}, nil, err
	}
	return f, sources, nil
}

type dashResponse struct {
	Code   string `json:"code"`
	Output struct {
		Choices []struct {
			Finish  string `json:"finish_reason"`
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Search struct {
			Results []Source `json:"search_results"`
		} `json:"search_info"`
	} `json:"output"`
}

type responsesEnvelope struct {
	Status string `json:"status"`
	Output []struct {
		Type   string `json:"type"`
		Status string `json:"status"`
		Action struct {
			Type    string   `json:"type"`
			Sources []Source `json:"sources"`
		} `json:"action"`
		Content []struct {
			Type        string `json:"type"`
			Text        string `json:"text"`
			Annotations []struct {
				Type string `json:"type"`
				Source
			} `json:"annotations"`
		} `json:"content"`
	} `json:"output"`
}

// unpack requires independent provider search metadata and HTTP(S) sources.
// A model saying "I searched" or printing fabricated URLs is insufficient.
func unpack(provider string, b []byte) (string, []Source, error) {
	incomplete := errors.New("AI 未返回完整研究结果，可能为拒答、截断或协议不兼容")
	unverified := errors.New("未收到可验证的联网搜索记录与来源，结果未采用")
	var raw string
	var results []Source
	if provider == "dashscope" {
		var d dashResponse
		if json.Unmarshal(b, &d) != nil || d.Code != "" || len(d.Output.Choices) != 1 || d.Output.Choices[0].Finish != "stop" {
			return "", nil, incomplete
		}
		raw = d.Output.Choices[0].Message.Content
		results = d.Output.Search.Results
	} else {
		var d responsesEnvelope
		if json.Unmarshal(b, &d) != nil || d.Status != "completed" {
			return "", nil, incomplete
		}
		searched := false
		var retrieved []Source
		for _, o := range d.Output {
			switch o.Type {
			case "web_search_call":
				if o.Status == "completed" && o.Action.Type == "search" {
					searched = true
					retrieved = append(retrieved, o.Action.Sources...)
				}
			case "message":
				for _, item := range o.Content {
					if item.Type == "refusal" {
						return "", nil, incomplete
					}
					if item.Type != "output_text" {
						continue
					}
					raw += item.Text
					for _, a := range item.Annotations {
						if a.Type == "url_citation" {
							results = append(results, a.Source)
						}
					}
				}
			}
		}
		if !searched {
			return "", nil, unverified
		}
		results = append(results, retrieved...)
	}
	seen := map[string]bool{}
	var sources []Source
	for _, s := range results {
		if !PublicURL(s.URL) || seen[s.URL] {
			continue
		}
		seen[s.URL] = true
		s.Title = strings.TrimSpace(s.Title)
		if s.Title == "" || len(s.Title) > 500 {
			u, _ := url.Parse(s.URL)
			s.Title = u.Hostname()
		}
		sources = append(sources, s)
		if len(sources) == 16 {
			break
		}
	}
	if len(sources) == 0 {
		return "", nil, unverified
	}
	if raw == "" {
		return "", nil, incomplete
	}
	return raw, sources, nil
}

// assembleStream extracts only final answer fragments and source records.
// Reasoning traces are ignored, never displayed or persisted. A truncated
// SSE stream must not be mistaken for a completed research report.
func assembleStream(raw []byte) ([]byte, error) {
	var text strings.Builder
	var sources []Source
	stopped := false
	errStream := errors.New("百炼响应中断、格式异常或模型未完成输出")
	for line := range bytes.Lines(raw) {
		line = bytes.TrimSpace(line)
		if bytes.HasPrefix(line, []byte("event:")) && bytes.Equal(bytes.TrimSpace(line[len("event:"):]), []byte("error")) {
			return nil, errStream
		}
		if !bytes.HasPrefix(line, []byte("data:")) {
			continue
		}
		body := bytes.TrimSpace(bytes.TrimPrefix(line, []byte("data:")))
		if bytes.Equal(body, []byte("[DONE]")) {
			break
		}
		var chunk dashResponse
		if json.Unmarshal(body, &chunk) != nil || chunk.Code != "" || len(chunk.Output.Choices) > 1 {
			return nil, errStream
		}
		sources = append(sources, chunk.Output.Search.Results...)
		for _, choice := range chunk.Output.Choices {
			if choice.Finish != "" && choice.Finish != "null" && choice.Finish != "stop" {
				return nil, errStream
			}
			text.WriteString(choice.Message.Content)
			if choice.Finish == "stop" {
				stopped = true
			}
		}
	}
	if !stopped || text.Len() == 0 {
		return nil, errStream
	}
	return json.Marshal(map[string]any{"output": map[string]any{
		"choices":     []any{map[string]any{"message": map[string]string{"content": text.String()}, "finish_reason": "stop"}},
		"search_info": map[string]any{"search_results": sources},
	}})
}
