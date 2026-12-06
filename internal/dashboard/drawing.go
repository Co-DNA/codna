// Package dashboard is pages that are dashboards (docs/adr/0036): a drawing,
// HTML someone wrote, shown in the page over the data the page holds. This
// package publishes one, serves its drawing with its page's data put in, and
// says what keeps its numbers current.
package dashboard

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"golang.org/x/net/html"

	"github.com/Co-DNA/codna/internal/markdown"
)

// CSP is the policy a drawing is served under. The drawing is HTML and
// script someone else wrote, shown to people signed in: sandboxed without
// allow-same-origin, it runs in an origin of its own that matches nothing,
// so it reaches no cookie, no session and nothing of the page around it, even
// opened on its own. Scripts only: it opens no window (its links are opened
// by the page around it, detached from it), downloads nothing and shows no
// dialog. It may load npm packages from three CDNs, by their library paths,
// and fonts from Google; it may fetch nothing and show no outside image.
//
// What no policy closes: WebRTC. A drawing can reach a STUN server of its
// choosing, so it can tell someone that it was opened, and send what it was
// handed -- its own page's data, which whoever wrote it could read already
// (docs/adr/0036).
const CSP = "sandbox allow-scripts; " +
	"default-src 'none'; " +
	"script-src 'unsafe-inline' 'unsafe-eval' " + libraries + "; " +
	"style-src 'unsafe-inline' https://fonts.googleapis.com " + libraries + "; " +
	"font-src https://fonts.gstatic.com data:; " +
	"img-src data: blob:; " +
	"connect-src 'none'; form-action 'none'; base-uri 'none'; frame-ancestors 'self'"

// libraries are where a drawing may load scripts and styles from: npm
// packages and cdnjs's libraries, by path, not any GitHub repository a CDN
// will also serve.
const libraries = "https://cdnjs.cloudflare.com/ajax/libs/ https://cdn.jsdelivr.net/npm/ https://unpkg.com/"

// Page is what a drawing is told of the page it is in.
type Page struct {
	Title   string
	Address string
	Version int32
	Updated time.Time
	// Theme is light or dark, as the page around it is shown.
	Theme    string
	Datasets []markdown.Dataset
	// State is what the page keeps of what people changed (docs/adr/0042).
	State []Kept
	// Editable says a change this drawing asks for, for this person, will be
	// taken.
	Editable bool
	// Sources are the data pages the page names (docs/adr/0042), as this
	// drawing is given them for this person.
	Sources []GivenSource
	// Origin is where this CoDNA is on the web (https://acme.codna.me), for
	// codna.href.
	Origin string
}

// given is what the drawing's script reads, as JSON.
type given struct {
	Page     pageView                   `json:"page"`
	Theme    string                     `json:"theme"`
	Data     map[string]json.RawMessage `json:"data"`
	Order    []string                   `json:"datasets"`
	Problems map[string]string          `json:"problems,omitempty"`
	State    map[string]json.RawMessage `json:"state"`
	Changed  map[string]ChangedView     `json:"changed"`
	Sources  map[string]sourceView      `json:"sources"`
	Origin   string                     `json:"origin"`
}

// sourceView is a data page as a drawing reads it: codna.sources[name],
// codna.stateOf(name) and codna.changedOf(name).
type sourceView struct {
	Page    pageView                   `json:"page"`
	State   map[string]json.RawMessage `json:"state"`
	Changed map[string]ChangedView     `json:"changed"`
}

type pageView struct {
	Title    string    `json:"title"`
	Address  string    `json:"address"`
	Version  int32     `json:"version"`
	Updated  time.Time `json:"updated_at"`
	Editable bool      `json:"editable"`
}

// ChangedView is who had a dashboard open when a key of its state was last
// changed, and when, as a drawing and the API say it.
type ChangedView struct {
	By string    `json:"by"`
	At time.Time `json:"at"`
}

// Drawing is a drawing as a browser is given it: the file, with its page's
// datasets and the script that hands them over put in at the start of its
// head. A dataset that is not JSON is left out, and named in
// codna.problems.
func Drawing(file []byte, p Page) []byte {
	theme := "light"
	if p.Theme == "dark" {
		theme = "dark"
	}
	g := given{
		Page:  pageView{Title: p.Title, Address: p.Address, Version: p.Version, Updated: p.Updated, Editable: p.Editable},
		Theme: theme, Data: map[string]json.RawMessage{}, Order: []string{},
		State: map[string]json.RawMessage{}, Changed: map[string]ChangedView{},
		Sources: map[string]sourceView{}, Origin: p.Origin,
	}
	problem := func(name, why string) {
		if g.Problems == nil {
			g.Problems = map[string]string{}
		}
		g.Problems[name] = why
	}
	// given counts what the drawing is handed, against MaxGivenBytes.
	given := 0
	for _, k := range p.State {
		g.State[k.Key] = k.Value
		g.Changed[k.Key] = ChangedView{By: k.ChangedByName, At: k.ChangedAt}
		given += len(k.Key) + len(k.Value)
	}
	for _, d := range p.Datasets {
		if !json.Valid([]byte(d.Value)) {
			problem(d.Name, "its block is not JSON")
			continue
		}
		g.Data[d.Name] = json.RawMessage(d.Value)
		g.Order = append(g.Order, d.Name)
		given += len(d.Value)
	}
	// A data page's datasets are read by its name and theirs: issues/tasks.
	// A page that would take what is handed over past the most is left out
	// whole, so a drawing never draws half of one.
	for _, src := range p.Sources {
		if src.Problem != "" {
			problem(src.Name, src.Problem)
			continue
		}
		size := 0
		for _, d := range src.Datasets {
			size += len(d.Value)
		}
		for _, k := range src.State {
			size += len(k.Key) + len(k.Value)
		}
		if given+size > MaxGivenBytes {
			problem(src.Name, fmt.Sprintf("too much data: a drawing is handed at most %d MB altogether", MaxGivenBytes>>20))
			continue
		}
		given += size
		view := sourceView{
			Page:  pageView{Title: src.Title, Address: src.Address, Version: src.Version, Updated: src.Updated, Editable: src.Editable},
			State: map[string]json.RawMessage{}, Changed: map[string]ChangedView{},
		}
		for _, k := range src.State {
			view.State[k.Key] = k.Value
			view.Changed[k.Key] = ChangedView{By: k.ChangedByName, At: k.ChangedAt}
		}
		g.Sources[src.Name] = view
		for _, d := range src.Datasets {
			name := src.Name + "/" + d.Name
			if !json.Valid([]byte(d.Value)) {
				problem(name, "its block is not JSON")
				continue
			}
			g.Data[name] = json.RawMessage(d.Value)
			g.Order = append(g.Order, name)
		}
	}
	// encoding/json escapes <, > and & in every string, raw values included,
	// so nothing in the data can close the element it is in.
	data, err := json.Marshal(g)
	if err != nil {
		data = []byte(`{"page":{},"theme":"light","data":{},"datasets":[],"state":{},"changed":{},"sources":{},"origin":""}`)
	}

	var head bytes.Buffer
	head.WriteString(`<meta charset="utf-8">`)
	head.WriteString(`<style id="codna-tokens">` + tokens(theme) + `</style>`)
	head.WriteString(`<script type="application/json" id="codna-data">`)
	head.Write(data)
	head.WriteString(`</script><script>` + runtime + `</script>`)

	at := headAt(file)
	out := make([]byte, 0, len(file)+head.Len()+16)
	out = append(out, file[:at.offset]...)
	if at.wrap {
		out = append(out, "<head>"...)
	}
	out = append(out, head.Bytes()...)
	if at.wrap {
		out = append(out, "</head>"...)
	}
	return append(out, file[at.offset:]...)
}

type insertion struct {
	offset int
	// wrap says the drawing has no head of its own there, so what is put in
	// is wrapped in one.
	wrap bool
}

// headAt is where what CoDNA adds goes: just inside the drawing's <head>, or
// where its head would be -- after <html>, after a doctype and comments, or
// at the very start of a fragment. Found with the tokenizer, so a <head> in a
// comment or a script's text is not taken for one.
func headAt(file []byte) insertion {
	z := html.NewTokenizer(bytes.NewReader(file))
	offset := 0
	afterHTML := -1
	for {
		tt := z.Next()
		raw := len(z.Raw())
		switch tt {
		case html.ErrorToken:
			if afterHTML >= 0 {
				return insertion{offset: afterHTML, wrap: true}
			}
			return insertion{offset: 0}
		case html.DoctypeToken, html.CommentToken:
			offset += raw
			continue
		case html.TextToken:
			if strings.TrimSpace(string(z.Raw())) == "" {
				offset += raw
				continue
			}
		case html.StartTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "html":
				offset += raw
				afterHTML = offset
				continue
			case "head":
				return insertion{offset: offset + raw}
			}
		}
		if afterHTML >= 0 {
			return insertion{offset: afterHTML, wrap: true}
		}
		// A fragment, or a page that starts with its body: what is added goes
		// first, after any doctype, as a head the parser makes of it.
		return insertion{offset: offset}
	}
}

// tokens are CoDNA's colours for the drawing, as CSS variables, and its
// defaults: the page's text and font, no margin, a transparent background so
// it sits on the page. Each default is :where, so the drawing's own CSS wins.
// The colours are plain values of the theme it is shown in, not light-dark(),
// because a chart drawn on a canvas reads a variable as a string and cannot
// work one out.
func tokens(theme string) string {
	var b strings.Builder
	b.WriteString(":root{color-scheme:" + theme)
	for _, c := range colours {
		value := c.light
		if theme == "dark" {
			value = c.dark
		}
		b.WriteString(";--codna-" + c.name + ":" + value)
	}
	b.WriteString(`;--codna-font:ui-sans-serif,system-ui,-apple-system,"Segoe UI",Roboto,"Noto Sans",sans-serif` +
		`;--codna-font-mono:ui-monospace,"SF Mono",Menlo,Consolas,monospace}` +
		`:where(html){background:transparent}` +
		`:where(body){margin:0;color:var(--codna-fg);font:15px/1.5 var(--codna-font)}`)
	return b.String()
}

// colours are web/src/app.css's, light and dark: the page's ink and
// surfaces, and its palette's inks as eight series.
var colours = []struct{ name, light, dark string }{
	{"bg", "#ffffff", "#191919"},
	{"panel", "#f9f8f7", "#202020"},
	{"fg", "#2c2c2b", "#f0efed"},
	{"muted", "#5f5e59", "#ada9a3"},
	{"border", "#e6e5e3", "#333331"},
	{"accent", "#2c2c2b", "#f0efed"},
	{"ok", "#197532", "#56d364"},
	{"warn", "#8a6410", "#d9a441"},
	{"bad", "#a33a2a", "#e08374"},
	{"series-1", "#2b65a3", "#7fb2ea"},
	{"series-2", "#a64d12", "#eb9b5e"},
	{"series-3", "#276b45", "#74c495"},
	{"series-4", "#7349a3", "#bb9ae6"},
	{"series-5", "#a63c71", "#e88bb8"},
	{"series-6", "#b0392f", "#ef8a80"},
	{"series-7", "#8a6410", "#d9a441"},
	{"series-8", "#6b6965", "#a8a5a0"},
}

// runtime is the script put in every drawing, before its own: codna.data
// and the rest of what it is told, and the height of what it draws, posted
// to the page around it so its frame is as tall as that. A link to anywhere
// but within the drawing is handed to the page, which opens it in a tab of
// its own that the drawing holds nothing of. Framed, it never
// scrolls: its frame is as tall as it is, and a scrollbar coming and going
// would narrow a chart drawn to its width, which would change its height,
// which would take the scrollbar away again.
//
// What the page keeps (docs/adr/0042) is codna.state, and codna.remember and
// codna.add ask the page around the drawing to change it: the drawing has no
// way to the API of its own. Each answers with a promise. A change made
// here or anywhere else is put into codna.state, and said to the drawing as
// a codna:state event on its window.
//
// Handing off (docs/adr/0042) is asked of the page too: codna.copy(text)
// puts text on the clipboard, and a mail link, clicked or given to
// codna.open, is opened by the page, as a web address is. The drawing says
// where in itself it is (its #...), and is put back there when the page
// loads it again.
//
// A data page the page names (docs/adr/0042) is read by the name the page
// gives it: codna.data('issues/tasks') is its dataset tasks,
// codna.sources.issues its title, address and version, codna.stateOf and
// codna.changedOf what it keeps, and codna.remember and codna.add change
// that with { on: 'issues' }. codna.href(address) is where a page is on the
// web, for a link to it.
const runtime = `(function(){'use strict';
var el=document.getElementById('codna-data');var g=JSON.parse(el.textContent);el.remove();
var data=g.data||{};var has=Object.prototype.hasOwnProperty;
var state=g.state||{};var changed=g.changed||{};var sources=g.sources||{};
function copy(v){return v===undefined?undefined:JSON.parse(JSON.stringify(v));}
var framed=window.parent!==window;
var asks={};var asked=0;var load=Math.random().toString(36).slice(2,12);
function ask(kind,body){return new Promise(function(done,fail){
if(!framed){fail(new Error('CoDNA: a drawing keeps nothing outside its page'));return;}
var id=load+'.'+(++asked);asks[id]=[done,fail];body.codna='dashboard-'+kind;body.ask=id;
window.parent.postMessage(body,'*');});}
function said(keys,on){var d={keys:keys};if(on!==undefined)d.on=on;
var e;try{e=new CustomEvent('codna:state',{detail:d});}catch(x){return;}
window.dispatchEvent(e);}
function kept(on){if(on===undefined)return{state:state,changed:changed};
return has.call(sources,on)?sources[on]:null;}
function keep(list,on){var to=kept(on);if(!to)return;var keys=[];
for(var i=0;i<list.length;i++){var k=list[i];if(!k||typeof k.key!=='string')continue;
if(k.value===undefined||k.value===null){delete to.state[k.key];delete to.changed[k.key];}
else{to.state[k.key]=k.value;to.changed[k.key]={by:k.by||'',at:k.at||''};}keys.push(k.key);}
if(keys.length)said(keys,on);}
function on(body,opt){if(opt&&opt.on!==undefined&&opt.on!==null)body.on=String(opt.on);return body;}
var pages={};for(var s in sources)if(has.call(sources,s))pages[s]=Object.freeze(sources[s].page||{});
window.codna=Object.freeze({
data:function(name){return has.call(data,name)?copy(data[name]):undefined;},
datasets:Object.freeze((g.datasets||[]).slice()),
page:Object.freeze(g.page||{}),
theme:g.theme==='dark'?'dark':'light',
problems:Object.freeze(g.problems||{}),
get state(){return copy(state);},
get changed(){return copy(changed);},
sources:Object.freeze(pages),
stateOf:function(name){return has.call(sources,name)?copy(sources[name].state):undefined;},
changedOf:function(name){return has.call(sources,name)?copy(sources[name].changed):undefined;},
href:function(address){return (g.origin||'')+'/d/'+encodeURI(String(address));},
remember:function(key,value,opt){return ask('remember',on({key:String(key),value:value===undefined?null:copy(value)},opt));},
add:function(key,by,opt){return ask('add',on({key:String(key),by:Number(by)},opt));},
copy:function(text){return ask('copy',{text:String(text)});},
open:function(href){var a=document.createElement('a');a.href=String(href);
if(framed)window.parent.postMessage({codna:'dashboard-open',href:a.href},'*');}});
function where(){if(framed)window.parent.postMessage({codna:'dashboard-at',hash:location.hash},'*');}
addEventListener('hashchange',where);
addEventListener('message',function(e){
if(e.source!==window.parent||!e.data||typeof e.data!=='object')return;var d=e.data;
if(d.codna==='dashboard-answer'){if(typeof d.ask!=='string'||!has.call(asks,d.ask))return;
var a=asks[d.ask];delete asks[d.ask];
if(d.error){a[1](new Error(String(d.error)));return;}
keep(Array.isArray(d.kept)?d.kept:[],typeof d.on==='string'?d.on:undefined);a[0](copy(d.value));}
else if(d.codna==='dashboard-state'&&d.state&&typeof d.state==='object'){
var to=typeof d.on==='string'?d.on:undefined;var was=kept(to);if(!was)return;
var keys=Object.keys(was.state).concat(Object.keys(d.state));
var now=d.changed&&typeof d.changed==='object'?d.changed:{};
if(to===undefined){state=d.state;changed=now;}else{sources[to].state=d.state;sources[to].changed=now;}
said(keys,to);}
});
document.documentElement.setAttribute('data-theme',window.codna.theme);
if(framed)document.documentElement.style.overflow='hidden';
for(var n in g.problems||{})console.error('CoDNA: the dataset '+n+' could not be read: '+g.problems[n]);
var told=-1;
function tell(){var h=Math.ceil(document.documentElement.getBoundingClientRect().height);
if(h!==told&&framed){told=h;window.parent.postMessage({codna:'dashboard-height',height:h},'*');}}
if(typeof ResizeObserver==='function')new ResizeObserver(tell).observe(document.documentElement);
addEventListener('load',tell);addEventListener('DOMContentLoaded',tell);
var here=location.href.split('#')[0];
document.addEventListener('click',function(e){
if(e.defaultPrevented||e.button!==0)return;
var a=e.target&&e.target.closest?e.target.closest('a[href]'):null;if(!a)return;
var to=a.href;if(to.split('#')[0]===here)return;
e.preventDefault();if(framed)window.parent.postMessage({codna:'dashboard-open',href:to},'*');
});
})();`
