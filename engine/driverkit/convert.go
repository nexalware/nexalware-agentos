package driverkit

import (
	driverv1 "github.com/nexalware/nexalware-agentos/engine/gen/nexalware/agentos/driver/v1"
)

// chatNames lists the chat models' names.
func chatNames(m Models) []string {
	names := make([]string, len(m.Chat))
	for i, c := range m.Chat {
		names[i] = c.Name
	}
	return names
}

// transcriptionNames lists the transcription models' names.
func transcriptionNames(m Models) []string {
	return audioNames(m.Transcription)
}

// speechNames lists the speech models' names.
func speechNames(m Models) []string {
	return audioNames(m.Speech)
}

// audioNames lists audio models' names.
func audioNames(models []AudioModel) []string {
	names := make([]string, len(models))
	for i, a := range models {
		names[i] = a.Name
	}
	return names
}

// toDescribe converts a driver's models to the protocol.
func toDescribe(m Models) *driverv1.DescribeResponse {
	res := &driverv1.DescribeResponse{}
	for _, c := range m.Chat {
		res.ChatModels = append(res.ChatModels, &driverv1.ChatModel{
			Name:                    c.Name,
			Tier:                    toTier(c.Tier),
			ContextWindow:           c.ContextWindow,
			AcceptsImages:           c.AcceptsImages,
			MinImageSide:            int32(c.MinImageSide),
			MaxOutputTokens:         c.MaxOutputTokens,
			StopSequencesUnreliable: c.StopSequencesUnreliable,
		})
	}
	for _, a := range m.Transcription {
		res.TranscriptionModels = append(res.TranscriptionModels, &driverv1.AudioModel{Name: a.Name})
	}
	for _, a := range m.Speech {
		res.SpeechModels = append(res.SpeechModels, &driverv1.AudioModel{Name: a.Name, Voices: a.Voices, Formats: a.Formats})
	}
	return res
}

// toTier converts a tier to the protocol.
func toTier(t Tier) driverv1.Tier {
	switch t {
	case TierFrontier:
		return driverv1.Tier_TIER_FRONTIER
	case TierStandard:
		return driverv1.Tier_TIER_STANDARD
	case TierSmall:
		return driverv1.Tier_TIER_SMALL
	}
	return driverv1.Tier_TIER_UNSPECIFIED
}

// fromRequest converts a protocol request.
func fromRequest(req *driverv1.CompleteRequest) Request {
	out := Request{Model: req.GetModel(), Stop: req.GetStop(), Temperature: req.Temperature}
	if req.MaxTokens != nil {
		out.MaxTokens = new(int(req.GetMaxTokens()))
	}
	for _, m := range req.GetMessages() {
		msg := Message{Role: fromRole(m.GetRole())}
		for _, p := range m.GetParts() {
			if img := p.GetImage(); img != nil {
				msg.Parts = append(msg.Parts, Part{Image: &Image{
					MediaType: img.GetMediaType(), Data: img.GetData(), Width: int(img.GetWidth()), Height: int(img.GetHeight()),
				}})
				continue
			}
			msg.Parts = append(msg.Parts, Part{Text: p.GetText()})
		}
		out.Messages = append(out.Messages, msg)
	}
	return out
}

// fromRole converts a protocol role.
func fromRole(r driverv1.Role) Role {
	switch r {
	case driverv1.Role_ROLE_SYSTEM:
		return RoleSystem
	case driverv1.Role_ROLE_ASSISTANT:
		return RoleAssistant
	}
	return RoleUser
}

// toReply converts a reply to the protocol; an empty finish reason is reported as stop.
func toReply(r Reply) *driverv1.CompleteResponse {
	finish := driverv1.FinishReason_FINISH_REASON_STOP
	switch r.FinishReason {
	case FinishLength:
		finish = driverv1.FinishReason_FINISH_REASON_LENGTH
	case FinishContentFilter:
		finish = driverv1.FinishReason_FINISH_REASON_CONTENT_FILTER
	case FinishOther:
		finish = driverv1.FinishReason_FINISH_REASON_OTHER
	}
	return &driverv1.CompleteResponse{
		Text:         r.Text,
		FinishReason: finish,
		Usage: &driverv1.Usage{
			InputTokens: r.Usage.InputTokens, OutputTokens: r.Usage.OutputTokens,
			CacheReadTokens: r.Usage.CacheReadTokens, CacheWriteTokens: r.Usage.CacheWriteTokens,
		},
		ResponseId: r.ResponseID,
		Model:      r.Model,
	}
}
