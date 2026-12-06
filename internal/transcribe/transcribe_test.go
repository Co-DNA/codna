package transcribe

import (
	"bytes"
	"encoding/json"
	"io"
	"mime"
	"mime/multipart"
	"strings"
	"testing"
)

// A meeting's tracks go as one multipart form whose length is known before a
// byte of it is read, with the list of tracks first and each track under its
// own part.
func TestTrackForm(t *testing.T) {
	tracks := []Track{
		{Speaker: "Nino Beridze", Offset: 0, Filename: "sync-t1.ogg", MIMEType: "audio/ogg", Size: 5, Body: strings.NewReader("aaaaa")},
		{Speaker: "Levan (guest)", Offset: 63.4, Filename: "sync-t2.ogg", MIMEType: "audio/ogg", Size: 3, Body: strings.NewReader("bbb")},
	}
	body, size, contentType, err := trackForm(tracks)
	if err != nil {
		t.Fatal(err)
	}
	data, err := io.ReadAll(body)
	if err != nil {
		t.Fatal(err)
	}
	if int64(len(data)) != size {
		t.Fatalf("form is %d bytes, said %d", len(data), size)
	}
	_, params, err := mime.ParseMediaType(contentType)
	if err != nil || !strings.HasPrefix(contentType, "multipart/form-data") {
		t.Fatalf("content type %q: %v", contentType, err)
	}
	mr := multipart.NewReader(bytes.NewReader(data), params["boundary"])

	p, err := mr.NextPart()
	if err != nil || p.FormName() != "tracks" || p.Header.Get("Content-Type") != "application/json" {
		t.Fatalf("first part: %v %v", err, p.Header)
	}
	var list []struct {
		Part, Speaker string
		Offset        float64
	}
	if err := json.NewDecoder(p).Decode(&list); err != nil || len(list) != 2 || list[1].Part != "t2" ||
		list[1].Speaker != "Levan (guest)" || list[1].Offset != 63.4 {
		t.Fatalf("list: %v %+v", err, list)
	}
	for i, want := range []string{"aaaaa", "bbb"} {
		p, err := mr.NextPart()
		if err != nil {
			t.Fatal(err)
		}
		got, _ := io.ReadAll(p)
		if p.FormName() != list[i].Part || p.FileName() != tracks[i].Filename ||
			p.Header.Get("Content-Type") != "audio/ogg" || string(got) != want {
			t.Fatalf("part %d: %s %s %v %q", i, p.FormName(), p.FileName(), p.Header, got)
		}
	}
	if _, err := mr.NextPart(); err != io.EOF {
		t.Fatalf("after the tracks: %v", err)
	}
}
