package antigravity

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"shioji/internal/domain"
)

type elicitationResponse struct {
	Action  string         `json:"action"`
	Content map[string]any `json:"content,omitempty"`
}

type questionOption struct {
	Const string
	Title string
}

type questionSchema struct {
	Type       string
	Required   []string
	Properties map[string]struct {
		Type, Title, Description, Format string
		Enum, EnumNames                  []string
		OneOf, AnyOf                     []questionOption
		MinLength, MaxLength             *int
		Minimum, Maximum                 *float64
		MinItems, MaxItems               *int
		Items                            struct {
			Enum, EnumNames []string
			OneOf, AnyOf    []questionOption
		}
	}
}

func (r *runtime) receiveQuestion(msg packet) error {
	var payload struct {
		SessionID, ToolCallID, Mode, Message, Title, URL string
		RequestedSchema                                  questionSchema
	}
	ctx := context.Background()
	decline := elicitationResponse{Action: "decline"}
	if json.Unmarshal(msg.Params, &payload) != nil {
		return r.reply(ctx, msg.ID, decline, nil)
	}
	request, turn, ok := r.requestSource(payload.SessionID, payload.ToolCallID)
	if !ok {
		return r.reply(ctx, msg.ID, decline, nil)
	}
	if payload.Mode == "url" {
		request.Kind = "external"
		request.Title = clip(strings.TrimSpace(firstNonempty(payload.Title, "Antigravity 需要外部操作")), 1024)
		request.Text = clip(strings.TrimSpace(payload.Message), 4096)
		request.URL = clip(strings.TrimSpace(payload.URL), 4096)
		return r.openRequest(nativeRequest{WireID: msg.ID, Request: request}, turn)
	}
	if payload.Mode != "form" {
		return r.reply(ctx, msg.ID, decline, nil)
	}
	paired := true
	fields := nativeQuestionFields(payload.RequestedSchema)
	if len(fields) == 0 {
		paired = false
		fields = genericFormFields(payload.RequestedSchema)
	}
	if len(fields) == 0 {
		return r.reply(ctx, msg.ID, decline, nil)
	}
	request.Kind = "form"
	request.Title = clip(strings.TrimSpace(firstNonempty(payload.Title, "Antigravity 提问")), 1024)
	if !paired && strings.TrimSpace(payload.Message) != "" {
		request.Text = clip(strings.TrimSpace(payload.Message), 4096)
	}
	request.Fields = fields
	return r.openRequest(nativeRequest{WireID: msg.ID, Request: request, PairedQuestions: paired}, turn)
}

func genericFormFields(schema questionSchema) []domain.FormField {
	if schema.Type != "object" || len(schema.Properties) == 0 || len(schema.Properties) > 32 {
		return nil
	}
	required := map[string]bool{}
	for _, id := range schema.Required {
		required[id] = true
	}
	ids := make([]string, 0, len(schema.Properties))
	for id := range schema.Properties {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	fields := make([]domain.FormField, 0, len(ids))
	for _, id := range ids {
		spec := schema.Properties[id]
		switch spec.Type {
		case "string", "number", "integer", "boolean", "array":
		default:
			return nil
		}
		f := domain.FormField{
			ID:          id,
			Title:       clip(strings.TrimSpace(firstNonempty(spec.Title, id)), 1024),
			Description: clip(strings.TrimSpace(spec.Description), 2048),
			Type:        spec.Type,
			Format:      spec.Format,
			Required:    required[id],
			MinLength:   spec.MinLength,
			MaxLength:   spec.MaxLength,
			Minimum:     spec.Minimum,
			Maximum:     spec.Maximum,
			MinItems:    spec.MinItems,
			MaxItems:    spec.MaxItems,
		}
		enumValues, enumNames := spec.Enum, spec.EnumNames
		oneOf, anyOf := spec.OneOf, spec.AnyOf
		if spec.Type == "array" {
			enumValues, enumNames = spec.Items.Enum, spec.Items.EnumNames
			oneOf, anyOf = spec.Items.OneOf, spec.Items.AnyOf
		}
		for i, value := range enumValues {
			label := value
			if i < len(enumNames) && strings.TrimSpace(enumNames[i]) != "" {
				label = enumNames[i]
			}
			f.Options = append(f.Options, domain.FormOption{Value: value, Label: clip(label, 512)})
		}
		for _, opt := range append(oneOf, anyOf...) {
			if opt.Const != "" {
				f.Options = append(f.Options, domain.FormOption{Value: opt.Const, Label: clip(firstNonempty(opt.Title, opt.Const), 512)})
			}
		}
		fields = append(fields, f)
	}
	return fields
}

// AGY exposes ask_question as an ACP form with numbered choice fields and
// paired free-text alternatives. Other elicitation schemas are not questions.
func nativeQuestionFields(schema questionSchema) []domain.FormField {
	count := len(schema.Properties)
	if schema.Type != "object" || count == 0 || count%2 != 0 || count > 24 {
		return nil
	}
	fields := make([]domain.FormField, 0, count)
	for i := 1; i <= count/2; i++ {
		key := "q" + strconv.Itoa(i)
		otherKey := key + "_other"
		field, other := schema.Properties[key], schema.Properties[otherKey]
		title := clip(strings.TrimSpace(field.Title), 4096)
		if title == "" || other.Type != "string" || len(other.OneOf) != 0 || field.Type != "string" && field.Type != "array" {
			return nil
		}
		options := field.OneOf
		if field.Type == "array" {
			options = field.Items.AnyOf
		}
		if len(options) < 2 || len(options) > 64 {
			return nil
		}
		choices := make([]domain.FormOption, 0, len(options))
		for j, option := range options {
			label := clip(strings.TrimSpace(option.Title), 512)
			if option.Const != strconv.Itoa(j+1) || label == "" {
				return nil
			}
			choices = append(choices, domain.FormOption{Value: option.Const, Label: label})
		}
		fields = append(fields,
			domain.FormField{ID: key, Title: title, Type: field.Type, Options: choices},
			domain.FormField{ID: otherKey, Title: "其他答案 · " + title, Type: "string"},
		)
	}
	return fields
}

func questionResponse(fields []domain.FormField, answer domain.Answer, paired bool) (elicitationResponse, error) {
	response := elicitationResponse{Action: answer.Decision}
	switch answer.Decision {
	case "cancel", "decline":
		return response, nil
	case "accept":
	default:
		return response, errors.New("该提问操作不可用")
	}
	content, err := domain.FormContent(fields, answer.Answers)
	if err != nil {
		return response, err
	}
	if paired {
		for i := 0; i < len(fields); i += 2 {
			field, other := fields[i], fields[i+1]
			custom, _ := content[other.ID].(string)
			if strings.TrimSpace(custom) != "" {
				if field.Type == "string" {
					delete(content, field.ID) // For a single choice, free text replaces a selected option.
				}
				continue
			}
			delete(content, other.ID)
			if selected, ok := content[field.ID]; !ok || field.Type == "array" && len(selected.([]string)) == 0 {
				return response, fmt.Errorf("请回答「%s」", field.Title)
			}
		}
	}
	response.Content = content
	return response, nil
}
