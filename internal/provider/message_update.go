package provider

import (
	"context"
	"errors"
	"fmt"

	"github.com/hashicorp/terraform-plugin-framework/attr"
	"github.com/hashicorp/terraform-plugin-framework/types"

	"github.com/kirchDev/terraform-provider-discord/internal/client"
)

type messageEdit struct {
	plan  messageFields
	live  messageWire
	body  map[string]any
	files []client.FilePart
}

func messageConflict(field string) error {
	return fmt.Errorf("%s changed since planning. Refresh and review a new plan before editing", field)
}

// Before writing, each managed value must still match the prior state or
// already match the plan. After writing, only the planned result is valid.
func (m messageFields) checkEdit(ctx context.Context, prior *messageFields, actual messageFields) error {
	confirm := prior == nil
	if confirm {
		prior = &m
	}
	for _, field := range []struct {
		name                  string
		plan, before, current attr.Value
	}{
		{"content", m.Content, prior.Content, actual.Content},
		{"embeds", embedRowsWithDefaults(ctx, m.Embeds, actual.Embeds, "title", attr.Value.IsUnknown), prior.Embeds, actual.Embeds},
		{"components_json", m.ComponentsJSON, prior.ComponentsJSON, actual.ComponentsJSON},
		{"suppress_embeds", m.SuppressEmbeds, prior.SuppressEmbeds, actual.SuppressEmbeds},
		{"is_components_v2", m.IsComponentsV2, prior.IsComponentsV2, actual.IsComponentsV2},
	} {
		if known(field.plan) && !field.plan.Equal(field.current) && !field.before.Equal(field.current) {
			if confirm {
				return fmt.Errorf("the edited message did not confirm the planned %s. Refresh and review a new plan", field.name)
			}
			return messageConflict(field.name)
		}
	}
	return nil
}

func (m messageFields) prepareEdit(ctx context.Context, prior messageFields, live messageWire) (messageEdit, error) {
	if known(prior.AuthorID) && prior.AuthorID.ValueString() != live.Author.ID {
		return messageEdit{}, messageConflict("message author")
	}
	current := prior
	if err := current.refresh(ctx, live); err != nil {
		return messageEdit{}, err
	}
	if err := m.checkEdit(ctx, &prior, current); err != nil {
		return messageEdit{}, err
	}
	if known(m.Files) && (!current.Files.Equal(prior.Files) || filesDrifted(prior.Attachments.Elements(), current.Attachments.Elements())) {
		return messageEdit{}, messageConflict("attachments")
	}
	if m.IsComponentsV2.ValueBool() && !prior.IsComponentsV2.ValueBool() {
		// Migration also clears legacy fields omitted from configuration.
		if m.legacyContent() || !prior.Content.Equal(current.Content) || !prior.Embeds.Equal(current.Embeds) || !prior.StickerIDs.Equal(current.StickerIDs) {
			return messageEdit{}, fmt.Errorf("cannot safely clear legacy content for Components V2. Refresh and review a new plan")
		}
	}
	m.Embeds = embedRowsWithDefaults(ctx, m.Embeds, current.Embeds, "title", attr.Value.IsUnknown)
	body, files, err := m.payload(ctx, &current, &live)
	if err != nil {
		return messageEdit{}, err
	}
	if len(body) > 0 && live.Flags&messageVoice != 0 {
		return messageEdit{}, fmt.Errorf("voice messages cannot be edited")
	}
	return messageEdit{plan: m, live: live, body: body, files: files}, nil
}

// Read back even an ambiguous upload failure. A successful upload must survive
// a later diagnostic so that the next plan does not send its bytes again.
func (e messageEdit) apply(ctx context.Context, c *client.Client, state *messageFields) (messageWire, error) {
	actual := e.live
	var writeErr error
	var reply messageWire
	if len(e.body) > 0 {
		channel, id := e.live.ChannelID, e.live.ID
		writeErr = sendMessage(ctx, c, "PATCH", messageRoute(channel, id), e.body, e.files, &reply)
		if writeErr == nil && (reply.ID != id || reply.ChannelID != channel || reply.Author.ID != e.live.Author.ID) {
			writeErr = fmt.Errorf("the edit response identified a different message, channel or author")
		}
		if writeErr != nil {
			reply = messageWire{}
			if len(e.files) == 0 {
				return e.live, writeErr
			}
		}
		fresh, err := ownMessage(ctx, c, channel, id)
		if err != nil {
			if writeErr != nil {
				return e.live, errors.Join(writeErr, err)
			}
			fresh, writeErr = reply, fmt.Errorf("reading the edited message: %w", err)
		}
		actual = fresh
	}

	observed := e.plan
	if !known(observed.Embeds) && actual.Flags&messageComponentsV2 == 0 {
		observed.Embeds = state.Embeds
	}
	// The plan's computed attachments can be unknown. Validate against the
	// request and the previously verified IDs instead.
	observed.Attachments = types.ListNull(state.Attachments.ElementType(ctx))
	if err := observed.refresh(ctx, actual); err != nil {
		return e.live, errors.Join(writeErr, err)
	}
	if want, sent := e.body["attachments"].([]map[string]any); sent {
		if !e.editedFilesMatch(actual.Attachments, want, reply) {
			if err := observed.bindFiles(ctx, e.partialFileIDs(want, reply), actual.Attachments); err != nil {
				return e.live, errors.Join(writeErr, err)
			}
			*state = observed
			return actual, errors.Join(writeErr, fmt.Errorf("the edited message did not confirm the planned attachments. Inspect the message and review a new plan before retrying"))
		}
	} else if known(e.plan.Files) && filesDrifted(state.Attachments.Elements(), observed.Attachments.Elements()) {
		return e.live, errors.Join(writeErr, messageConflict("attachments"))
	}
	*state = observed
	return actual, errors.Join(writeErr, e.plan.checkEdit(ctx, nil, observed))
}
