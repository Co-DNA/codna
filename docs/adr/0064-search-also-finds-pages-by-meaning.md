# 0064 · Search also finds pages by what they mean, where management switches it on

**Status:** Accepted · 2026-11-30; built the same day. Tornike chose, on 2026-11-30, that the
vectors are made by Gemini on the instance's key, and that management switches it on for an
instance, off at first. Prompted by Tela, which fuses word search with vector search (in CoDNA's
own knowledge base: `wiki:research/ambient-tela-memstore-what-codna-can-learn`, idea 3). It builds
what [search.md](../search.md#search-by-meaning) had planned and left waiting on an embedding provider.

## Context

Search matches words. A person who asks for "refunds for cancelled plans" does not find the page
titled "Pro rata reimbursement", and a question asked in Georgian does not find a page written in
English, though both are about the same thing. An AI tool that searches and finds nothing answers
from elsewhere, or reports a gap that is not one.

Finding by meaning needs every page turned into vectors by an embedding model, and each query
too. That raises two questions a word index never did: whose model, and whether page text may be
sent to it at all.

## Decision

**Where management switches it on, search finds pages by meaning as well as by words. Each page is
cut into passages, each passage is turned into a vector by Gemini's embedding model on the
instance's key, and a search blends the pages whose words match with the pages whose passages mean
something close to the query. It is off until management switches it on, because switching it on
sends every page's text to the model's provider.**

### Making the vectors

- **A page is cut into passages** at its headings, about 1,600 characters each, each carrying the
  page's title and the headings above it. One vector over a long page averages every topic in it
  into something that matches nothing well.
- **Gemini embeds them:** `gemini-embedding-2`, 768 numbers a passage, asked on the instance's
  Gemini key. Management may name another Gemini embedding model.
- **In the background.** A worker embeds pages whose text changed since they were last embedded,
  a few at a time, and starts with everything there is when it is first switched on. A page that
  cannot be embedded is tried again in an hour.
- **Passages are kept in the search engine,** in a collection of their own beside the pages,
  with the page's readers on each. They are derived, like the rest of the index: dropped and made
  again from Postgres at any time.
- **Who can read a page is kept on its passages** by the same events that keep the page's index
  entry: a share revoked reaches the passages when it reaches the page. A deleted page's passages
  go with it.

### Searching

- **A search asks both.** The words, as before; and the query's own vector, against the passages
  the person can read. The two lists are merged, so a page found both ways comes first.
- **The merge uses how close, not only the order** (changed 2026-11-30, after the first real
  instance). Merging the two lists by rank alone put meeting transcripts with three scattered
  words of a five-word question above the pages the question was about, and a page that merely
  had all ten common words of a question above one far closer. A page's score is now how close
  its nearest passage is, from 1 down to 0 at the cut-off, plus 0.25 where it has every word of
  the query, less down the word results. A page with only some of the words gets nothing for
  them: where no page has every word, the word search drops words until something matches, which
  says little about the page.
- **Raw material counts as a little farther than it measures** (0.03). Raw is the evidence, and
  a question in a person's own words lies closer to talk in the same words than to the page
  written from it. Between two pages about as close, the written one comes first.
- **A page found only by meaning** shows the passage that matched in place of a highlighted
  snippet, and says it was found by meaning.
- **Only passages close enough count.** The nearest passage to any query is not always about it;
  past a set distance, a passage is left out.
- **Every hit is still confirmed against Postgres,** as a word hit is, before it is shown.
- **When the model cannot be asked** (no key, the month's budget spent, the provider down), the
  search answers by words alone. It never fails for want of a vector.
- **Everywhere search is:** the web pages, the `search` tool over MCP, a brief on a subject
  ([0061](0061-an-ai-tool-asks-for-a-brief-of-where-to-look.md)), the chat.

### The switch, and the cost

- **Management switches it on and off,** for the instance, and sees how many pages are embedded,
  how many wait, and why the last one failed.
- **It needs a Gemini key and a model budget with something left.** Embedding is counted against
  the instance's monthly budget at the model's list price, with every ask and chat message.
- **Switched off,** searches go by words alone and nothing is sent. The passages already made are
  kept, and are used again when it is switched back on.

## Consequences

- **Page text goes to Google** where this is on: every page once, then each changed page, and each
  search query. Transcription and the chat already send text there on the same instances; search
  sends more of it, and sends what people type to find things.
- **A search takes one more call,** to embed the query: a few hundred milliseconds. Recent queries
  are remembered for a few minutes.
- **A page just written is found by words at once and by meaning a little later,** when the worker
  has reached it.
- **The distance that counts as close is one number for every instance,** set from a first test.
  Too loose, and unrelated pages follow the real ones; too tight, and meaning finds little.
- **Past the first hundred results, a search is by words alone.** Blending is done on the best of
  each list.
- **Cost is small:** a page of 2,000 words is about three thousand tokens, embedded once.

## Alternatives rejected

- **A model inside the search engine.** Nothing would leave the instance and no key would be
  needed. The hosted server has 7 GB of memory for six instances, and each would need about half a
  gigabyte more; and how well a small model does in Georgian is unknown.
- **An embedding service of our own** in Tbilisi. Nothing would go abroad, and one model would
  serve every instance. It is a service to build, deploy and watch, and may follow: the source of
  the vectors is one function.
- **On wherever a key exists.** Nobody would have chosen to send their pages' text to a provider.
- **One vector for each page.** Simpler, and a long page would match nothing well.
- **A second tool for searching by meaning,** as Tela has. Two doors make an AI tool choose, and
  it chooses the one it knows.
