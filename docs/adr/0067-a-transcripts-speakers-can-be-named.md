# 0067 · A transcript's speakers can be named, and a named voice is recognised in later recordings

**Status:** Accepted · 2026-12-02, reworked 2026-12-03, widened 2026-12-07. Built: naming a
speaker, on the page and through an AI tool, by whoever added the recording and by the people its
transcript is shared with; remembering the named voice; naming it in later recordings. Amends
[0017](0017-recordings-become-raw-transcripts.md), which left naming people "for whoever reads the
transcript" and gave them no way to do it. Prompted by uploads: Tornike asked, on 2026-12-02,
whether a recording's `Speaker 1` and `Speaker 2` could carry people's names, and on 2026-12-03
said how it should work: "I tell my AI agent that Speaker 1 is Tornike", it remembers that voice,
and the next meeting says Tornike.

The first version of this record, a day older, kept a voice only after a separate agreement by the
person speaking, and let only a person name a speaker. Both changed; the section
[What changed on 2026-12-03](#what-changed-on-2026-12-03) says why. Until 2026-12-07 only whoever
added a recording named its speakers;
[What changed on 2026-12-07](#what-changed-on-2026-12-07) says why that widened.

## Context

An uploaded or browser-made recording comes back from the transcription service with the engine's
labels: `Speaker 1`, `Speaker 2` ([transcription](../transcription.md)). The engine tells voices
apart; it does not know whose they are. A meeting held in CoDNA does not have the problem, because
each person is recorded on their own track and the track carries their name
([0018](0018-meetings-recorded-per-person.md)).

A transcript that says `Speaker 2` agreed to something is weak evidence. A person reading it has to
listen to find out who that was, and an AI tool distilling it into the wiki cannot say who decided
what. People who were in the room know the answer at a glance, and had nowhere to put it: raw is
never edited ([0004](0004-three-spaces.md)). And having said it once, they should not have to say it
again for every recording the same people are in.

Two things were looked at for knowing a voice again:

- **Asking the engine.** The hosted service's engine has no way to enrol a voice. Its labels are
  anonymous, and it is unsure of itself past two speakers. It can be handed a clip of each known
  person ahead of the recording and asked to use their names, which is how the hosted service
  already keeps one label on one voice across the pieces of a long recording. Measured there in
  October 2026: every second right with three distinct voices, and two similar voices merged into
  one. A language model asked "which of these people is this" also tends to answer with one of
  them, so a stranger gets a colleague's name.
- **Comparing voiceprints.** A small model turns a stretch of someone's speech into a list of
  numbers, a voiceprint, and two voiceprints of one person lie close together whatever language is
  spoken. Each speaker the engine told apart is compared with the voiceprints kept, and the
  comparison gives a closeness, so "nobody we know" is an answer it can give.

## Decision

**A wrong name is worse than `Speaker 2`.** Everything below follows from that: a person's word
comes first, a voice is matched only by a measure that can say "unknown", and a name given by voice
is marked as such until a person confirms it.

### Naming a speaker

**Someone who can read the transcript says who a speaker is, and every paragraph of that speaker
carries the name.** Whoever added the recording, and the people its page is shared with. There are
two ways to say it, and they do the same thing:

- In the web UI the speaker's label is pressed, in the transcript or in the recording's panel, and
  a name is typed. The people of the instance are offered, and any name can be written, since the
  speaker is often someone outside it.
- To their AI tool, in a conversation: "Speaker 1 is Nino." The tool calls `name_speaker`
  ([MCP](../mcp.md)). The tool is told to name only whom the person named, and not to guess a name
  from what is said in the recording.

**It is a new version of the page, not an edit.** The words and the times stay exactly as the
engine gave them. Only the label changes. The engine's own version stays in the page's history,
with who named whom and when, as any version does. This is the same act as a newer copy of a
source arriving ([0016](0016-imports-into-raw.md)) or a meeting being renamed: the source is the
recording, and the person who was there knows something about it the engine did not.

**The page says which names a person gave.** Its frontmatter `speakers` lists the names as they
now stand, and `named_speakers` says, for each name given, which of the engine's labels it
replaced:

```yaml
speakers: [Nino Beridze, Speaker 2]
named_speakers:
  Nino Beridze: [Speaker 1]
```

So a reader, and an AI tool, can tell a name a person vouched for from a label nobody has looked
at.

**Two labels given one name become one speaker.** An engine sometimes splits one person in two.
Naming both `Speaker 1` and `Speaker 3` "Nino Beridze" is how that is put right, and
`named_speakers` then lists both. Naming them apart again is not offered: the earlier version is in
the history for that.

**Only a person who can read the transcript, in person or through their own AI tool in a
conversation.** Whoever added the recording, and anyone its page is shared with: by name, through a
group, or through its folder. Not management, not an agent with its own account
([0021](0021-agents-are-members.md)), and not a run nobody watches
([0060](0060-a-run-nobody-watches-changes-nothing-people-wrote.md)). Someone who cannot read the
page is told there is no such page. A share taken back takes the naming with it.

**Whoever added the recording is told when someone else names its speakers.** Their inbox says who
did, once for each person until it is read, and links the page; the page's history says which
speaker was given which name, by whom. A name they do not agree with is put right the way it was
given, by naming the speaker again, and the version before stays in the history.

**A name is words.** Up to 200 characters, as the transcription contract allows a speaker. It is
not tied to an account: most of the people in a recording have none.

### Remembering the voice

**Naming a speaker remembers their voice, where the transcription service gives voiceprints.** The
person asked for one act, not two: they say who it is, and from then on it is known. In the web UI
a ticked box, "Remember this voice", says so and can be cleared; `name_speaker` takes
`remember: false` for the same. Named without remembering, the name is on this page and nowhere
else.

**The service makes voiceprints; the core keeps them and compares them.** A voiceprint is made from
audio by a model, and the core holds no model ([0010](0010-mcp-first-no-llm-inside.md)). So the
contract gains one optional part: with a transcript, a service may send a voiceprint of each
speaker, the name of the model that made them, and how close two voiceprints of that model must be
to be one person ([transcription](../transcription.md#voiceprints)). A service that sends none
works as before, and nothing is remembered. What the core does with them is arithmetic: keep the
ones of a recording with the recording, copy a speaker's under a name when a person names them, and
measure how close a new one is to the ones kept.

**Voiceprints are not on the page.** They stay with the recording, in the database. A transcript's
page is shared, exported and read by AI tools; a list of numbers that identifies a person has no
business there.

**A remembered voice belongs to whoever named it, and is used only for their recordings.** Dana's
naming of Nino is not used on Erin's recordings, and Erin cannot see that Dana named anyone. This
is the smallest circle that does what was asked, and it means nobody finds their voice known to a
colleague's uploads because a third person named them once. An instance-wide set of voices, kept by
its people together, is left for when it is asked for.

That holds when the recording is someone else's. Erin, naming Nino in a recording Dana added and
shared with her, keeps Nino's voice for herself: the recordings Erin adds name it, and Dana's next
recording does not, because Dana named nobody. The voice stays Erin's if the share is later taken
back, as a named voice outlives its recording.

**The person sees what is remembered, and forgets it.** Settings lists the names, with how many
recordings each was named in, and a Forget button that deletes every voiceprint under that name.
Naming a speaker with `remember` off forgets what was kept of that speaker of that recording. A
person's voiceprints go when their account goes. They do not go when the recording is deleted: the
voice was the point of remembering, not the recording.

**Made true on 2026-12-05.** Neither half of that held as built. An account is never deleted, only
switched off, so nothing went with it; and a recording was never deleted, so what it kept of every
speaker stayed after its transcript was purged. Now, when an account is switched off, the voices
its person named are deleted, and so is what their recordings kept of each speaker: switched on
again, they start with none. A voice someone else named in one of their recordings is that
person's, and stays. And when a transcript is purged
from the trash, its recording goes with it, with the audio and its speakers' voiceprints. A named
voice still outlives the recording it was named in, as above.

### Naming a voice in later recordings

**When a transcript arrives with voiceprints, each speaker is compared with the voices its owner
has named.** A speaker takes a name only when their voiceprint is as close to one of that person's
as the service's threshold asks, and closer by the service's margin than to anyone else's. The
others stay as the engine labelled them. Voiceprints of one model are compared only with others of
the same model.

**One name goes to one speaker of a recording**, the closest. Two speakers both close to Nino are
the engine splitting one person, or one of them is somebody else; which, a voice cannot say, and a
person can.

**A name given by voice is marked.** The first version of the page already carries it, so search
and AI tools read "Nino Beridze" and not `Speaker 1`. Its frontmatter says where the name came
from:

```yaml
speakers: [Nino Beridze, Speaker 2]
recognised_speakers:
  Nino Beridze: [Speaker 1]
```

The web UI shows such a name as "by voice", and asks "Is this Nino Beridze?" when it is pressed.
Saying yes, in the UI or through `name_speaker` with the same name, moves it to `named_speakers`
and remembers this recording's voiceprint too, so each confirmation makes the next match surer.
Saying no is naming them who they are.

**Meetings are left alone.** Their speakers come named by their tracks. A guest who joined as
"iPhone" is renamed like any speaker, and nothing of their voice is kept, because a track has no
voiceprint.

### What was measured

The hosted service uses a small open speaker model (ERes2Net from the 3D-Speaker project,
Apache-2.0, 192 numbers a voiceprint) on a processor, beside the transcriber, and sends a threshold
of 0.65 and a margin of 0.1 with it. Checked in December 2026 on two sets, each speaker on two
separate days, one day kept and the other compared:

- **Read English, clean** (28 readers of LibriSpeech): no two different readers scored above 0.47,
  and the same reader scored 0.67 or more on thirty seconds of speech. Everyone known was named,
  and no stranger was.
- **Georgian, as people record themselves on phones** (40 speakers of Common Voice): 11 of 20 known
  speakers were named, none wrongly, and 1 of 20 strangers was given a name. That pair scores 0.81
  under every model tried, and is almost surely one person under two ids.

So on rough audio a known voice goes unnamed about as often as not, and a stranger is rarely named.
That is the side to err on. A voice that goes unnamed is named by its person once more, and that
adds a second voiceprint to compare with. Other models tried were worse or unusable; the threshold
is the service's to send, so a better model changes nothing in the core.

A voiceprint is made from up to 75 seconds of a speaker's longest unbroken stretches. A speaker
who said less than ten seconds gets none, and their voice is not remembered.

### What changed on 2026-12-03

The first version of this record kept a voice only for a person with an account who had agreed
themself, held it in the transcription service, and let no AI tool name anyone. Tornike asked for
the plain thing instead, and three points gave way:

- **An AI tool names a speaker, on its person's word.** The objection was that an AI tool does not
  change raw. It still does not on its own judgement: the person says who it is, and the tool
  carries the sentence, as it carries "share this with Erin". Guessing a name from the conversation
  stays out.
- **Naming remembers.** A second, separate yes from each speaker would mean almost nobody is ever
  remembered, since most speakers have no account to say yes with. The one who names them decides,
  can decline per speaker, and can forget later.
- **The core keeps the voiceprints.** Kept with the person who named them, beside their recordings,
  under the instance's own backups and deletion, and never leaving the instance. The service
  computes and forgets.

### What changed on 2026-12-07

Until then only whoever added a recording named its speakers, and "anyone who can read the page
names its speakers" was among the alternatives rejected: more names sooner, and a quiet way to put
words in someone's mouth on a page that is not yours.

Recordings fetched from a meeting service showed what that cost. Such a recording is filed for the
meeting's organiser and shared with the people who were invited
([0066](0066-a-teams-recording-is-shared-with-the-people-invited.md)). Everyone in the meeting
knows whose voice is whose, and all but one of them could only read `Speaker 3` and ask the
organiser to do the naming. Tornike met it on 2026-12-07, on a meeting he was in and had not
organised, and asked for it to change.

So the rule follows who can read the transcript, and the objection is met by making the act loud
instead of forbidding it: the version says who named whom, as it always did, and whoever added the
recording is told. What stays as it was: a person, in person or through their own tool; a name is
words; the voice is the namer's.

**A voiceprint is biometric data, and this record does not settle what the law asks.** Whether the
people recorded must be told or must agree depends on where an instance's people are and on what
the recordings are of; that is for whoever runs the instance to settle, as it is for recording them
at all. Two things in the build are there because of it: the hosted service makes voiceprints for
an instance only once staff switch it on for that instance, and it is off until then; and what is
remembered is one person's, visible to them, and theirs to delete.

## Consequences

- A transcript reads as a conversation between people, search finds a recording by who spoke in
  it, and an AI tool writing a wiki page from it can say who said what, from the first version.
- A raw page gains versions that a person caused, beyond renaming a meeting, and since 2026-12-07
  a person other than the one who added it. The rule holds as [0004](0004-three-spaces.md) states
  it: nobody types into raw, and each version says who brought it.
- A person who only reads a recurring meeting's recordings names its speakers again each time:
  what they named is known in their own recordings, and the organiser's next one is compared with
  the organiser's voices. Voices kept by an instance's people together would end that; it is still
  left for when it is asked for.
- Someone who reads a transcript keeps a voiceprint of a speaker they name in it, though the
  recording is not theirs, and keeps it after the page stops being shared with them.
- The database holds biometric data: a voiceprint of every speaker of a recording that came with
  them, named or not, and named copies. Backups hold it too. An instance whose service sends none
  holds none.
- A recording transcribed before its service sent voiceprints has none, so naming its speakers
  remembers nothing.
- Names are free text, so the same person can be "Nino" in one transcript and "Nino Beridze" in
  another, and then has two remembered voices. Offering the instance's people, and a name arriving
  by voice already spelled, make that rarer.
- Changing the service's model orphans what was remembered under the old one: the voiceprints stay
  listed and match nothing until the same people are named again.
- The core knows the shape of a transcript's paragraphs in two places: where it writes them and
  where it renames a speaker in them.

## Alternatives rejected

- **Clips of known people handed to the engine with each request.** Quick to build on what the
  hosted service already does. Rejected as the way to name people: it guesses rather than abstains,
  it merged similar voices when measured, it holds about six people, and every clip is paid for
  again with each piece.
- **The service keeps the voiceprints and names the speakers itself.** One place for the model and
  its data. But the service would need to know people, who named them and who may forget them,
  which is the core's business, and a self-hosted service would have to build all of that to take
  part.
- **A separate agreement by each speaker before their voice is kept.** The first version of this
  record. Right for a voice bank an organisation keeps; too much for "remember who this is" said by
  one person about their own recordings, and impossible for speakers with no account.
- **Voices shared across the instance.** Named once by anyone, known to everyone's recordings. More
  useful, and a person's voice then follows them into uploads they know nothing of. Left for when
  an instance asks for it, as a choice its people make.
- **Names kept beside the page and drawn over it.** The transcript would stay byte for byte the
  engine's. But an AI tool reading the page, a search, and an export would still say `Speaker 1`,
  and they are who the names are for.
- **Letting people edit a transcript freely.** Fixing a misheard word is a real wish. It makes raw
  something people write in, and the wiki is where a corrected account belongs.
- **Only whoever added the recording names its speakers.** The rule until 2026-12-07. It kept a
  page's names to one person's say-so, and left everyone else who was in the meeting unable to say
  what they knew.
- **Someone the page is shared with suggests a name, and whoever added the recording accepts it.**
  Safer than a write, and one more thing waiting in the organiser's inbox for every speaker of
  every meeting; the names would mostly not arrive. Telling them afterwards asks nothing of them.
- **An AI tool names the speakers from what is said** ("thanks, Nino"). Often right, and worth
  returning to as a suggestion the adder accepts. Not as a write.
- **Naming each paragraph separately**, for when the engine gives a line to the wrong speaker. A
  different fix for a different fault, left for when it is asked for.
