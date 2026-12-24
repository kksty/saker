package settings

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/kksty/saker/internal/aop"
	"github.com/kksty/saker/internal/modelclient"
)

type ModelProbe struct {
	Probed        bool     `json:"probed"`
	Available     bool     `json:"available"`
	Error         string   `json:"error,omitempty"`
	ReturnedModel string   `json:"returned_model,omitempty"`
	MS            int64    `json:"ms"`
	Models        []string `json:"models,omitempty"`
	Source        string   `json:"source,omitempty"`
}

func (s *Store) CheckModel(ctx context.Context, m Model) ModelProbe {
	c, err := modelclient.NewWithProvider(m.BaseURL, m.APIKey, m.Model, m.Provider)
	if err != nil {
		return ModelProbe{Error: err.Error(), Source: "self"}
	}
	c.MaxTokens = 256
	ctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	started := time.Now()
	result, err := c.Check(ctx)
	out := ModelProbe{Probed: true, MS: time.Since(started).Milliseconds(), Source: "self"}
	if err != nil {
		out.Error = s.ProbeError(m, err.Error())
	} else {
		out.Available = true
		out.ReturnedModel = result.ReturnedModel
	}
	return out
}

func (m Model) connectProbe() aop.LLMProbe {
	return aop.LLMProbe{
		Provider: m.Provider,
		BaseURL:  m.BaseURL,
		APIKey:   m.APIKey,
		Model:    m.Model,
	}
}

func (s *Store) CheckModelOnline(ctx context.Context, baseURL, token string, m Model, includeModels bool) (ModelProbe, error) {
	client := aop.New(baseURL, token)
	probe := m.connectProbe()
	started := time.Now()
	result, err := client.ProbeLLM(ctx, probe)
	if err != nil {
		var connectErr *aop.ConnectError
		if errors.As(err, &connectErr) && strings.EqualFold(connectErr.Code, "invalid_argument") {
			return ModelProbe{
				Probed: true, Available: false, Source: "host",
				Error: s.ProbeError(m, connectErr.Message),
				MS:    time.Since(started).Milliseconds(),
			}, nil
		}
		return ModelProbe{}, err
	}
	out := ModelProbe{
		Probed: true, Available: result.OK, Source: "host",
		MS: time.Since(started).Milliseconds(),
	}
	if result.OK {
		out.ReturnedModel = result.Model
	}
	if result.LatencyMS > 0 {
		out.MS = result.LatencyMS
	}
	if result.Error != "" {
		out.Error = s.ProbeError(m, result.Error)
	}
	if includeModels {
		if models, modelErr := client.ListModels(ctx, probe); modelErr == nil && models.Supported {
			out.Models = models.Models
		}
	}
	return out, nil
}

func (s *Store) ModelsOnline(ctx context.Context, baseURL, token string, m Model) (models []string, ok bool, err error) {
	result, err := aop.New(baseURL, token).ListModels(ctx, m.connectProbe())
	if err != nil {
		return nil, false, err
	}
	if result.Error != "" {
		return nil, false, errors.New(s.ProbeError(m, result.Error))
	}
	if !result.Supported {
		return nil, false, nil
	}
	return result.Models, true, nil
}

func (s *Store) ProbeError(m Model, text string) string {
	if m.APIKey != "" {
		text = strings.ReplaceAll(text, m.APIKey, "***")
	}
	return s.redactSecrets(text)
}

func (s *Store) redactSecrets(text string) string {
	if text == "" {
		return ""
	}
	for _, secret := range s.SecretValues() {
		if secret != "" {
			text = strings.ReplaceAll(text, secret, "***")
		}
	}
	return text
}
