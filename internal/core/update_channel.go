package core

import "regexp"

type UpdateChannel string

const (
	UpdateChannelStable  UpdateChannel = "stable"
	UpdateChannelRC      UpdateChannel = "rc"
	UpdateChannelPreview UpdateChannel = "preview"
)

func (c UpdateChannel) Valid() bool {
	return c == UpdateChannelStable || c == UpdateChannelRC || c == UpdateChannelPreview
}

var ReleaseVersion = regexp.MustCompile(`^[0-9]{1,9}\.[0-9]{1,9}\.[0-9]{1,9}(-(alpha|beta|rc)[1-9][0-9]{0,8})?$`)

func (c UpdateChannel) Allows(tag string, prerelease bool) bool {
	if len(tag) > 0 && (tag[0] == 'v' || tag[0] == 'V') {
		tag = tag[1:]
	}
	m := ReleaseVersion.FindStringSubmatch(tag)
	if m == nil || prerelease != (m[2] != "") {
		return false
	}
	switch c {
	case UpdateChannelStable:
		return !prerelease
	case UpdateChannelRC:
		return !prerelease || m[2] == "rc"
	case UpdateChannelPreview:
		return true
	default:
		return false
	}
}
