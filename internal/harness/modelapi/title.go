package modelapi

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"shioji/internal/domain"
)

// TitleSelector belongs to one live API catalog. Never share rejections
// between profiles, even when two endpoints advertise identical model IDs.
type TitleSelector struct {
	mu       sync.Mutex
	rejected map[string]time.Time
}

var ErrTitleModelRejected = errors.New("模型服务拒绝了所选标题模型")

func (s *TitleSelector) Generate(ctx context.Context, models []domain.Model, current string, run func(domain.Model) (string, error)) (string, error) {
	candidates := titleCandidates(models, current)
	if len(candidates) == 0 {
		return "", errors.New("当前 API 目录没有可用的标题模型")
	}
	s.mu.Lock()
	for id, until := range s.rejected {
		if time.Now().After(until) {
			delete(s.rejected, id)
		}
	}
	candidates = slices.DeleteFunc(candidates, func(m domain.Model) bool {
		_, blocked := s.rejected[m.ID]
		return blocked
	})
	s.mu.Unlock()

	// Only a definitive rejection allows a second request. A timeout or
	// missing reply does not establish whether generation was billed.
	for _, model := range candidates[:min(2, len(candidates))] {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		title, err := run(model)
		if !errors.Is(err, ErrTitleModelRejected) {
			return title, err
		}
		s.mu.Lock()
		if s.rejected == nil {
			s.rejected = make(map[string]time.Time)
		}
		s.rejected[model.ID] = time.Now().Add(10 * time.Minute)
		s.mu.Unlock()
	}
	return "", ErrTitleModelRejected
}

func TitleEffort(model domain.Model) string {
	for _, level := range []string{"none", "minimal", "low", "medium", "high", "xhigh", "max"} {
		if slices.Contains(model.Efforts, level) {
			return level
		}
	}
	return ""
}

func titleCandidates(models []domain.Model, current string) []domain.Model {
	if current == "" {
		for _, m := range models {
			if m.Default {
				current = m.ID
				break
			}
		}
	}
	family, _ := titleFamily(current)
	var preferred [3][]domain.Model
	var other []domain.Model
	var fallback domain.Model
	for _, m := range models {
		if m.ID == "" {
			continue
		}
		f, rank := titleFamily(m.ID)
		switch {
		case rank >= 0 && f == family:
			preferred[rank] = append(preferred[rank], m)
		case rank >= 0:
			other = append(other, m)
		case m.ID == current:
			fallback = m
		}
	}
	out := slices.Concat(preferred[0], preferred[1], preferred[2], other)
	if fallback.ID != "" {
		out = append(out, fallback)
	}
	return out
}

// Match model IDs, not display labels or provider namespaces. Rank only
// known text variants. Catalog order breaks ties without guessing prices.
func titleFamily(id string) (string, int) {
	id = strings.ToLower(id)
	id = id[strings.LastIndexByte(id, '/')+1:]
	tokens := strings.FieldsFunc(id, func(r rune) bool { return r == '-' || r == '_' || r == ':' || r == '.' })
	for _, token := range tokens {
		switch token {
		case "embed", "embedding", "embeddings", "rerank", "reranker", "image", "audio", "tts", "transcribe", "realtime", "vision", "vl", "video", "reasoner", "thinking", "search", "moderation", "live", "asr", "omni", "distill", "translator", "ocr":
			return "", -1
		}
	}
	if len(tokens) == 0 {
		return "", -1
	}
	family := strings.TrimRight(tokens[0], "0123456789")
	var variants []string
	switch family {
	case "gpt":
		variants = []string{"luna", "nano", "mini"}
	case "claude":
		variants = []string{"haiku"}
	case "gemini":
		variants = []string{"flash-lite", "flash"}
	case "deepseek":
		variants = []string{"flash", "chat"}
	case "qwen":
		variants = []string{"flash", "turbo"}
	default:
		if slices.Contains(tokens, "luna") {
			return "gpt", 0
		}
		return "", -1
	}
	name := "-" + strings.Join(tokens, "-") + "-"
	for rank, variant := range variants {
		if strings.Contains(name, "-"+variant+"-") {
			return family, rank
		}
	}
	return family, -1
}
