package inference

import (
	"context"
	"encoding/json"
)

const attachFileName = "attach_file"

// ReplyFile is a validated attach_file call. It names either a file by its
// cleaned workspace-relative Path or the operation that took a Screenshot.
// Computer and Workspace are both set or both empty, and only with Path.
type ReplyFile struct {
	Path       string `json:"path"`
	Computer   string `json:"computer"`
	Workspace  string `json:"workspace"`
	Screenshot string `json:"screenshot"`
}

const outsideAttachText = "rejected: attach_file takes a path relative to the workspace it reads from"

var (
	attachScreenshotField = field{name: "screenshot", nonEmpty: true, maxBytes: 128, desc: "The operation_id of a computer_desktop screenshot taken in this run. Use it instead of path."}

	attachFields = []field{
		{name: "path", nonEmpty: true, maxBytes: 4096, desc: "File path relative to the workspace root. Without computer and workspace it is in the local workspace."},
		{name: "computer", nonEmpty: true, maxBytes: 128, desc: "The exact ID of the paired computer that holds path. Requires workspace."},
		{name: "workspace", nonEmpty: true, maxBytes: 256, desc: "The workspace of that computer that holds path. Requires computer."},
		attachScreenshotField,
	}
	pinnedAttachFields = []field{
		{name: "path", nonEmpty: true, maxBytes: 4096, desc: "File path relative to the workspace root on the selected paired computer."},
		attachScreenshotField,
	}
)

const attachDescription = "Attach one file to your reply, so that the user can view and save it where they are. " +
	"Naming a path in your answer does not give them the file. Use it for results the user asked for, and for a screenshot only when they should receive it. " +
	"Pass exactly one of path or screenshot. A copy is saved with this reply: at most 10 files, each a non-empty regular file of up to 20 MB with a single hard link; copy a file that has several. " +
	"Returns a receipt, never the content. On an error nothing was attached."

func attachFileFields(pinned bool) []field {
	if pinned {
		return pinnedAttachFields
	}
	return attachFields
}

func withAttachFile(tools toolset, call toolHandler, remote RemoteComputer, attach func(context.Context, ReplyFile) (string, error)) (toolset, toolHandler) {
	if call == nil || attach == nil {
		return tools, call
	}
	tools.pinnedFiles = remote != nil && remote.Preselected()
	return extend(tools, specFields(attachFileName, attachDescription, attachFileFields(tools.pinnedFiles))), func(ctx context.Context, name string, args json.RawMessage) (string, error) {
		if name != attachFileName {
			return call(ctx, name, args)
		}
		var file ReplyFile
		if err := json.Unmarshal(args, &file); err != nil {
			return "", err
		}
		if file.Path != "" {
			file.Path, _ = localPath(file.Path)
		}
		return attach(ctx, file)
	}
}

func checkReplyFile(args json.RawMessage) string {
	var f ReplyFile
	_ = json.Unmarshal(args, &f)
	switch {
	case (f.Path == "") == (f.Screenshot == ""):
		return `pass exactly one of "path" or "screenshot"`
	case (f.Computer == "") != (f.Workspace == ""):
		return `"computer" and "workspace" must be passed together`
	case f.Screenshot != "" && f.Computer != "":
		return `"screenshot" takes no "computer" or "workspace"`
	}
	return ""
}
