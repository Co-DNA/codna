package mcpserver

import (
	"context"
	"fmt"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// Saying who a transcript's speakers are (docs/adr/0067): the person tells
// their AI tool that Speaker 1 is Nino, and the tool says so here, on a
// transcript the person can read. The voice is remembered with the name,
// where the transcription service gives voiceprints, and named in the
// person's own later recordings.

type nameSpeakerIn struct {
	Document string `json:"document" jsonschema:"Address like raw:2026/12/board-call, or a document id: the transcript of a recording, the person's own or one shared with them"`
	Speaker  string `json:"speaker" jsonschema:"Who to name, as the page calls them now: an engine's label like Speaker 1, or a name given before"`
	Name     string `json:"name" jsonschema:"The person's name, as the one you work with gave it, at most 200 characters"`
	Remember *bool  `json:"remember,omitempty" jsonschema:"Default true: the speaker's voice is kept with the name, and named in later recordings. false names them on this page only, and forgets what was kept of this speaker"`
}

type nameSpeakerOut struct {
	Address  string   `json:"address"`
	Version  int32    `json:"version"`
	Speakers []string `json:"speakers"`
	// Remembered is whether the speaker's voice is kept under the name now.
	Remembered bool `json:"remembered"`
}

func (s *Server) addNameSpeaker() {
	addTool(s, &mcp.Tool{
		Name:  "name_speaker",
		Title: "Say who a speaker is",
		Description: "When the person you work with tells you who a speaker of a transcript is (\"Speaker 1 is Nino\"), " +
			"say so here: every line of that speaker carries the name, as the page's next version. It works on the " +
			"transcript of a recording the person added, and on one shared with them; whoever added that one is " +
			"told. Where the transcription service gives voiceprints, the speaker's voice is remembered with the " +
			"name, for this person, and their own later recordings name that voice by themselves; a name given " +
			"that way is in the page's recognised_speakers, and is put right, or confirmed, with this tool too. " +
			"Name only whom the person named: do not guess a name from what is said in the recording.",
		Annotations: &mcp.ToolAnnotations{IdempotentHint: true, DestructiveHint: ptrFalse()},
	}, func(ctx context.Context, req *mcp.CallToolRequest, in nameSpeakerIn) (*mcp.CallToolResult, nameSpeakerOut, error) {
		actor, err := actorFrom(req)
		if err != nil {
			res, _ := toolError("%v", err)
			return res, nameSpeakerOut{}, nil
		}
		doc, err := s.cfg.Documents.Get(ctx, actor, in.Document)
		if err != nil {
			res, _ := toolError("%s", describeError("name a speaker of "+in.Document, err))
			return res, nameSpeakerOut{}, nil
		}
		remember := in.Remember == nil || *in.Remember
		named, err := s.cfg.Recordings.NameSpeaker(ctx, actor, doc.ID, in.Speaker, in.Name, remember)
		if err != nil {
			res, _ := toolError("%s", describeError("name a speaker of "+doc.Address.String(), err))
			return res, nameSpeakerOut{}, nil
		}
		out := nameSpeakerOut{Address: doc.Address.String(), Version: doc.Version, Speakers: []string{}, Remembered: named.Remembered > 0}
		if after, err := s.cfg.Documents.Get(ctx, actor, doc.ID.String()); err == nil {
			out.Version = after.Version
			if list, ok := after.FrontmatterExtra["speakers"].([]any); ok {
				for _, sp := range list {
					if name, ok := sp.(string); ok {
						out.Speakers = append(out.Speakers, name)
					}
				}
			}
		}
		name := strings.Join(strings.Fields(in.Name), " ")
		msg := fmt.Sprintf("%s is %s in %s now (v%d).", strings.Join(strings.Fields(in.Speaker), " "), name, out.Address, out.Version)
		switch {
		case out.Remembered:
			msg += fmt.Sprintf(" Their voice is remembered: in this person's own later recordings it is named %s by itself.", name)
		case !named.Voiced:
			msg += " No voiceprint of this speaker came with the recording (the transcription service gives none here, " +
				"or they said too little), so their voice is not remembered."
		default:
			msg += " Their voice is not kept."
		}
		return &mcp.CallToolResult{Content: text("%s", msg)}, out, nil
	})
}
