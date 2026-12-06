package importer

// Report is what an import says when it is done: what landed, and everything
// it did not bring over, with why. Nothing an export held is passed over
// silently, except what operating systems leave in a zipped folder.
type Report struct {
	Format string `json:"format"`
	// Folder is the address of the folder the pages went into.
	Folder string `json:"folder"`
	// Archive is the uploaded file's name.
	Archive string `json:"archive"`

	Created   int `json:"created"`
	Updated   int `json:"updated"`
	Unchanged int `json:"unchanged"`
	// LinksRewritten counts links between pages of the export, pointed at
	// where those pages now are.
	LinksRewritten int `json:"links_rewritten"`
	// Files counts the images the pages keep as their own, each page's
	// once, whether new to the page or held from an earlier import.
	Files int `json:"files"`

	// Failed are pages that could not be read; the rest went on without them.
	Failed []Issue `json:"failed"`
	// Warnings are pages read with something worth a second look, most often
	// a PDF that yielded almost no text.
	Warnings []Issue `json:"warnings"`
	// Skipped are images and attachments no page kept: files a page cannot
	// hold, images the export left out or shows from the web, files nobody
	// referred to.
	Skipped []Issue `json:"skipped"`
	// Unresolved are links left as words, because nothing in the export was
	// at the other end.
	Unresolved []LinkIssue `json:"unresolved"`
	// Kept are pages deleted here since an earlier import; a re-import leaves
	// them deleted.
	Kept []Issue `json:"kept"`
	// Missing are pages an earlier import brought that this export no longer
	// holds. They stay as they are.
	Missing []Issue `json:"missing"`
	// Ignored are the export's own files -- styles, icons, a second copy of a
	// table -- and anything refused as unsafe.
	Ignored []Issue `json:"ignored"`

	// More says how many entries a list left out, past MaxListed.
	More map[string]int `json:"more,omitempty"`
}

// Issue is one file or page a report mentions.
type Issue struct {
	// Path is where it sat in the archive.
	Path string `json:"path"`
	// Name is what the export called it, when that is not its path: a
	// Confluence attachment is stored under a number.
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
	// Page is the address of the page it concerns: the page that failed, or
	// the first page that used the image.
	Page string `json:"page,omitempty"`
}

// LinkIssue is a link left as words.
type LinkIssue struct {
	// Page is the address of the page the link is in.
	Page string `json:"page"`
	Href string `json:"href"`
	Text string `json:"text"`
}

// MaxListed is the most entries one list of a report holds. An export of
// twenty thousand pages with an image on each would otherwise make a report
// nobody reads and a row nobody wants.
const MaxListed = 500

func (r *Report) add(list *[]Issue, name string, i Issue) {
	if len(*list) >= MaxListed {
		r.more(name)
		return
	}
	*list = append(*list, i)
}

func (r *Report) addLink(l LinkIssue) {
	if len(r.Unresolved) >= MaxListed {
		r.more("unresolved")
		return
	}
	r.Unresolved = append(r.Unresolved, l)
}

func (r *Report) more(name string) {
	if r.More == nil {
		r.More = map[string]int{}
	}
	r.More[name]++
}

// normalize makes every list present, so a client reads [] rather than null.
func (r *Report) normalize() {
	for _, l := range []*[]Issue{&r.Failed, &r.Warnings, &r.Skipped, &r.Kept, &r.Missing, &r.Ignored} {
		if *l == nil {
			*l = []Issue{}
		}
	}
	if r.Unresolved == nil {
		r.Unresolved = []LinkIssue{}
	}
}
