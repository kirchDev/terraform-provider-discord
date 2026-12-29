package provider

import (
	"github.com/hashicorp/terraform-plugin-framework/resource"
	"github.com/hashicorp/terraform-plugin-framework/types"
)

// NewMediaChannelResource shares post and tag management with GUILD_FORUM.
func NewMediaChannelResource() resource.Resource {
	return &forumChannelResource{kind: channelTypeMedia}
}

type mediaChannelResourceModel struct {
	postChannelFields
	HideMediaDownloadOptions types.Bool `tfsdk:"hide_media_download_options"`
}
