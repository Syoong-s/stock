package desk

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/Syoong-s/stock/app/internal/market"
	"github.com/Syoong-s/stock/app/internal/research"
	"github.com/Syoong-s/stock/app/internal/store"
)

// Preview reads the persisted seven-day snapshot. The request is held
// in memory only until confirmed, replaced, cancelled or invalidated.
func (s *Service) Preview(symbol string) (research.Request, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[symbol]
	if st == nil || st.Paused || st.week == nil {
		return research.Request{}, errors.New("请先恢复订阅并刷新行情")
	}
	if st.cancelResearch != nil {
		return research.Request{}, errors.New("正在生成研究，请勿重复提交")
	}
	if st.failure != "" {
		return research.Request{}, errors.New("行情更新失败，请先刷新")
	}
	if issue := market.Freshness(s.now(), st.week.Quote); issue != "" {
		return research.Request{}, errors.New(issue)
	}
	data, err := s.files.Bytes(symbol, store.Week)
	if err != nil {
		return research.Request{}, errors.New("记录文件还未就绪，请等待刷新完成")
	}
	// The user can browse and edit their data directory. Never forward
	// unknown fields added by another program, even with the same ticker.
	expected, err := json.Marshal(st.week)
	if err != nil || !bytes.Equal(expected, data) {
		return research.Request{}, errors.New("本地行情文件已变化，请先刷新再预览")
	}
	request, err := research.Prepare(s.prefs.Settings.AI, symbol, data, s.now())
	if err != nil {
		return research.Request{}, err
	}
	st.pending = &request
	return request, nil
}

// Analyze consumes one preview exactly once. The UI cannot supply its own
// arbitrary file path, system prompt, recipient or bearer token here.
func (s *Service) Analyze(symbol, digest string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if err := s.writable(); err != nil {
		return err
	}
	st := s.watch[symbol]
	if st == nil || st.Paused || st.pending == nil || st.pending.Digest != digest || st.cancelResearch != nil {
		return errors.New("请求已取消或失效，请重新预览")
	}
	r := *st.pending
	st.pending = nil
	now := s.now().In(market.Beijing)
	if now.Sub(r.AsOf) > 5*time.Minute || now.Before(r.AsOf) || r.Config != s.prefs.Settings.AI {
		return errors.New("预览已过期，请重新打开")
	}
	if st.failure != "" || st.week == nil || st.week.Quote.Date != r.QuoteAt.In(market.Beijing).Format(time.DateOnly) || market.Freshness(now, st.week.Quote) != "" {
		return errors.New("行情已失效，请刷新后重新预览")
	}
	if s.prefs.Secret == "" {
		return errors.New("请先在设置中填写 API 密钥")
	}
	key, err := s.vault.Open(s.prefs.Secret, r.Endpoint)
	if err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(s.ctx)
	st.cancelResearch = cancel
	st.aiError = ""
	hours := s.prefs.Settings.Hours
	s.wg.Add(1)
	go func() {
		defer s.wg.Done()
		defer cancel()
		findings, sources, err := s.ai.Run(ctx, r, key)
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.closed || s.watch[symbol] != st {
			return
		}
		st.cancelResearch = nil
		if ctx.Err() != nil {
			return
		}
		if err != nil {
			st.aiError = err.Error()
			return
		}
		at := s.now().In(market.Beijing)
		report := research.Report{Reference: r.Reference, Config: r.Config, Created: at, Expires: at.Add(time.Duration(min(hours, findings.ValidHours)) * time.Hour), QuoteAt: r.QuoteAt,
			Digest: r.Digest, Findings: findings, Sources: sources}
		if !report.Validate(symbol) {
			st.aiError = "研究内容未通过安全校验"
			return
		}
		archive := struct {
			research.Report
			Request research.Request `json:"request"`
		}{report, r}
		if s.files.Write(symbol, store.Report, archive) != nil {
			st.aiError = "研究结果无法保存，未加入模型"
			return
		}
		st.report = &report
		s.record(st, at)
	}()
	return nil
}

// CancelAnalysis stops a pending or running analysis. A provider may have
// already received the request, so cancellation does not imply a refund.
func (s *Service) CancelAnalysis(symbol string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if st := s.watch[symbol]; st != nil {
		st.pending = nil
		if st.cancelResearch != nil {
			st.cancelResearch()
		}
	}
}

// SourceURL only opens a link returned in the selected stock's verified
// provider metadata. A frontend-supplied arbitrary URL is never launched.
func (s *Service) SourceURL(symbol string, index int) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	st := s.watch[symbol]
	if st == nil || st.report == nil || index < 0 || index >= len(st.report.Sources) {
		return "", errors.New("来源不存在")
	}
	link := st.report.Sources[index].URL
	if !research.PublicURL(link) {
		return "", errors.New("来源地址不受支持")
	}
	return link, nil
}

// Folder permits opening the application root or an existing stock folder.
func (s *Service) Folder(symbol string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if symbol == "" {
		return s.files.Root, nil
	}
	if s.watch[symbol] == nil {
		return "", errors.New("订阅不存在")
	}
	return s.files.Path(symbol, store.Week)
}
