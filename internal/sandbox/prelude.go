package sandbox

// prelude is the JavaScript that wraps a user's script.
//
// It does three jobs, in this order, and the order is the point:
//
//  1. Build the context object the script is called with.
//  2. Remove everything ambient -- every global that is not named as kept,
//     which takes Date, console, the engine's own std and os, and the
//     dynamic-evaluation escapes -- and fix Math.random, so a run is
//     reproducible from its record and the reviewable surface is the context
//     object alone.
//  3. Evaluate the user's script and call its default export -- or, in the
//     inputs phase, its inputs export, which says what sources CoDNA should
//     read before the default export is called with the answers
//     (docs/adr/0025).
//
// The script is evaluated with `Function` *after* the globals are removed, so
// it cannot reach what step 2 took away. Everything the prelude itself needs
// is captured in locals before removal.
const prelude = `
(function () {
  var rawContext = __codna_context;
  var source = __codna_script;
  var checkOnly = __codna_check;

  var hostFind = __codna_find;
  var hostGet = __codna_get;
  var hostBacklinks = __codna_backlinks;
  var hostGaps = __codna_gaps;
  var hostMediaLink = __codna_media_link;
  var hostAction = __codna_action;
  var hostLog = __codna_log;
  var hostInputs = __codna_inputs;

  var parse = JSON.parse;
  var stringify = JSON.stringify;
  var MakeFunction = Function;

  var ctx = parse(rawContext);

  function freeze(value) {
    if (value === null || typeof value !== 'object') return value;
    for (var key in value) freeze(value[key]);
    return Object.freeze(value);
  }

  // The subject document is frozen so a script cannot mutate what it was given
  // and then act on its own edit, which would read as though CoDNA had agreed.
  var doc = freeze(ctx.doc || null);

  function ref(target) {
    if (target === null || target === undefined) return '';
    if (typeof target === 'string') return target;
    if (typeof target === 'object') return target.address || target.id || '';
    return String(target);
  }

  function propose(action, options) {
    if (options && options.document) action.document = ref(options.document);
    hostAction(stringify(action));
  }

  var codna = Object.freeze({
    find: function (query) { return parse(hostFind(stringify(query || {}))); },
    get: function (target) { return parse(hostGet(ref(target))); },
    backlinks: function (target) { return parse(hostBacklinks(ref(target))); },
    // What AI tools could not find, in the folders the owner reads
    // (docs/adr/0058): { pathPrefix, status, limit }.
    gaps: function (query) { return parse(hostGaps(stringify(query || {}))); },
    // A stand-in for a link to the recording a page holds, or null: it
    // becomes a link, good for options.expires ('30m', '2h'), only in a
    // call's body or query, when the call is made (docs/adr/0055).
    mediaLink: function (target, options) {
      return parse(hostMediaLink(ref(target), stringify(options || {})));
    },
  });

  var actions = Object.freeze({
    share: function (principal, permission, options) {
      propose({ type: 'share', principal: String(principal),
                permission: permission ? String(permission) : 'read' }, options);
    },
    unshare: function (principal, options) {
      propose({ type: 'unshare', principal: String(principal) }, options);
    },
    addTag: function (tag, options) {
      propose({ type: 'add_tag', tag: String(tag) }, options);
    },
    removeTag: function (tag, options) {
      propose({ type: 'remove_tag', tag: String(tag) }, options);
    },
    notify: function (principal, message, options) {
      propose({ type: 'notify', principal: String(principal), message: String(message) }, options);
    },
    suggestLink: function (target, rationale, options) {
      propose({ type: 'suggest_link', target: ref(target),
                rationale: rationale ? String(rationale) : '' }, options);
    },
    // A wiki page marked outdated, with what is wrong (docs/adr/0056): the
    // subject, or { document } as the other actions take it. Applied after
    // the run, as the owner, named with the automation. A script never
    // marks a page checked.
    markOutdated: function (reason, options) {
      propose({ type: 'mark_outdated', rationale: reason === undefined ? '' : String(reason) }, options);
    },
    // A change to a page, in edit_document's shape, for its editors to
    // accept or reject (docs/adr/0035). Applied after the run, as the owner.
    suggestEdit: function (page, edits, reason, options) {
      var asked = { type: 'suggest_edit', document: ref(page),
                    payload: edits === undefined ? null : edits,
                    rationale: reason === undefined ? '' : String(reason) };
      if (options && options.title !== undefined) asked.title = String(options.title);
      if (options && options.tags !== undefined) asked.tags = options.tags;
      propose(asked);
    },
    // A post goes to a connection the instance's management made, by name,
    // after the run (docs/adr/0023). The script never sees where it goes.
    post: function (connection, payload) {
      propose({ type: 'post', target: String(connection),
                payload: payload === undefined ? null : payload });
    },
    // A call goes to an API connection, with a method its owner allows, to
    // a path beneath its address, after the run (docs/adr/0028).
    // With options.then, its answer runs this automation again, handed
    // then back (docs/adr/0030).
    call: function (connection, request, options) {
      var asked = { type: 'call', target: String(connection),
                    payload: request === undefined ? null : request };
      if (options && options.then !== undefined) asked.then = options.then;
      propose(asked);
    },
    // A file fetched from an API connection with a GET, after the run,
    // kept as a recording at request.into (docs/adr/0055). With
    // options.then, the page made runs this automation again.
    import: function (connection, request, options) {
      var asked = { type: 'import', target: String(connection),
                    payload: request === undefined ? null : request };
      if (options && options.then !== undefined) asked.then = options.then;
      propose(asked);
    },
    // What the automation keeps for its next runs (docs/adr/0029): a key set
    // to a value, null taking it out; and a number added to, by the
    // database, so runs at once both count.
    remember: function (key, value) {
      propose({ type: 'remember', target: String(key),
                payload: value === undefined ? null : value });
    },
    add: function (key, by) {
      propose({ type: 'add', target: String(key), payload: by === undefined ? 1 : by });
    },
    // This automation runs again later, at a time ('3d', '2h', '30m' or a
    // time to come), handed then back; a key replaces the step waiting
    // under it (docs/adr/0031).
    later: function (when, then, options) {
      var asked = { type: 'later', target: String(when) };
      if (then !== undefined) asked.then = then;
      if (options && options.key !== undefined) asked.key = String(options.key);
      propose(asked);
    },
    // A question put to people, as the owner, after the run
    // (docs/adr/0045). Its answer runs this automation again, handed
    // options.then back.
    putQuestion: function (question, options) {
      var asked = { type: 'put_question', payload: question === undefined ? null : question };
      if (options && options.then !== undefined) asked.then = options.then;
      propose(asked);
    },
    // An email goes to members of the instance -- an address, 'me' or
    // 'group:slug' -- after the run (docs/adr/0023).
    email: function (principal, subject, body, options) {
      propose({ type: 'email', principal: String(principal),
                subject: String(subject === undefined ? '' : subject),
                body: String(body === undefined ? '' : body) }, options);
    },
    // A page in output, written as the owner after the run: made, or a
    // new version of the one there (docs/adr/0026). With data in place of
    // content, the named datasets of a dashboard's page (docs/adr/0036);
    // with a drawing, a dashboard of its own, drawn as that page is
    // (docs/adr/0037).
    write: function (page) {
      page = page || {};
      var asked = { type: 'write', document: ref(page.into),
                    title: page.title === undefined ? '' : String(page.title),
                    content: page.content === undefined ? '' : String(page.content) };
      if (page.data !== undefined) asked.data = page.data;
      if (page.drawing !== undefined && page.drawing !== null) asked.drawing = ref(page.drawing);
      propose(asked);
    },
    // An ask goes to the automation's model after the run; its answer is
    // the page at options.into, written as the owner (docs/adr/0026).
    ask: function (prompt, options) {
      options = options || {};
      var documents = [];
      var given = options.documents || [];
      for (var i = 0; i < given.length; i++) documents.push(ref(given[i]));
      propose({ type: 'ask', prompt: String(prompt === undefined ? '' : prompt),
                documents: documents, document: ref(options.into),
                title: options.title === undefined ? '' : String(options.title) });
    },
    log: function (message) { hostLog(String(message)); },
  });

  // Everything ambient goes now, before the user's script is compiled.
  //
  // What stays is named; everything else on the global object is removed,
  // whatever it is. Named the other way round, a list of what to take away
  // missed what the engine brings of its own: QuickJS's std and os, which
  // open files, sleep and print, were left for every script to use. A global
  // nobody listed is now one a script does not have.
  //
  // Date and Math.random are withheld so a run can be replayed from its
  // automation_runs record and produce the same actions; event.at supplies the
  // timestamp. performance and navigator are a clock and a description of the
  // machine. WeakRef and FinalizationRegistry show when memory was collected,
  // which no replay repeats, and SharedArrayBuffer and Atomics can wait with
  // no clock to stop them.
  //
  // The timers are the quietest hazard here. Work scheduled on one runs after
  // the script has returned, or never -- a script that queued its actions
  // inside a setTimeout callback would report success having done nothing
  // at all.
  //
  // eval, Function and the function constructors go because the script is
  // read before it runs (it may not import), and code made from text while it
  // runs would not have been read.
  var keep = Object.create(null);
  [
    'globalThis', 'undefined', 'NaN', 'Infinity',
    'Object', 'Array', 'String', 'Number', 'Boolean', 'Symbol', 'BigInt', 'Math', 'JSON', 'RegExp',
    'Map', 'Set', 'WeakMap', 'WeakSet', 'Promise', 'Proxy', 'Reflect', 'Iterator',
    'Error', 'AggregateError', 'EvalError', 'RangeError', 'ReferenceError', 'SyntaxError', 'TypeError',
    'URIError', 'InternalError', 'DOMException',
    'ArrayBuffer', 'DataView', 'Int8Array', 'Uint8Array', 'Uint8ClampedArray', 'Int16Array', 'Uint16Array',
    'Int32Array', 'Uint32Array', 'Float16Array', 'Float32Array', 'Float64Array', 'BigInt64Array',
    'BigUint64Array',
    'parseInt', 'parseFloat', 'isNaN', 'isFinite', 'encodeURI', 'encodeURIComponent', 'decodeURI',
    'decodeURIComponent', 'escape', 'unescape',
    // The binding's own: how a value made in Go is told from one made here.
    'QJS_PROXY_VALUE',
  ].forEach(function (name) { keep[name] = true; });
  Object.getOwnPropertyNames(globalThis).forEach(function (name) {
    if (keep[name]) return;
    var gone = false;
    try { gone = delete globalThis[name]; } catch (e) {}
    if (!gone || name in globalThis) {
      throw new Error('the sandbox could not take ' + name + ' away, so no script is run');
    }
  });
  var noCodeFromText = function () {
    throw new Error('an automation script cannot make code from text');
  };
  [function () {}, async function () {}, function* () {}, async function* () {}].forEach(function (f) {
    Object.defineProperty(Object.getPrototypeOf(f), 'constructor',
      { value: noCodeFromText, writable: false, configurable: false, enumerable: false });
  });
  Math.random = function () {
    throw new Error('Math.random is unavailable: automation runs must be reproducible');
  };

  // An ES module's export syntax is not valid in a function body, so the
  // shapes a script may take are normalised here: a default export, and an
  // inputs export beside it, as a function or a const. Each is common in what
  // an agent writes, and rejecting any would be a trap. The leading ';' keeps
  // a line starting with '(' from calling what came before it.
  //
  // Strict, as the module the script is written as would be. Without it a
  // write to what the script is handed, frozen above, was dropped without a
  // word: a script that added a day into its state in place kept nothing,
  // and its run said ok.
  var body = '"use strict";\nvar __codna_main, __codna_in;\n' + source
    .replace(/export\s+default\s+async\s+function/, ';__codna_main = async function')
    .replace(/export\s+default\s+function/, ';__codna_main = function')
    .replace(/export\s+default\s+/, ';__codna_main = ')
    .replace(/export\s+async\s+function\s+inputs\b/, ';__codna_in = async function inputs')
    .replace(/export\s+function\s+inputs\b/, ';__codna_in = function inputs')
    .replace(/export\s+(?:const|let|var)\s+inputs\s*=/, ';__codna_in =') +
    '\n;return { main: __codna_main, inputs: __codna_in };';

  // source(name, request) is what an inputs export returns, one for each
  // read: which source, and what to ask it.
  function sourceRequest(name, request) {
    var out = {};
    if (request && typeof request === 'object') {
      for (var key in request) out[key] = request[key];
    }
    out.source = String(name);
    return out;
  }

  var exported = MakeFunction('source', body)(sourceRequest);
  var entry = exported.main;
  var reads = exported.inputs;
  if (typeof entry !== 'function') {
    throw new Error('the script must export a default function');
  }
  if (reads !== undefined && typeof reads !== 'function') {
    throw new Error('inputs must be exported as a function');
  }
  var isAsync = function (f) { return Object.prototype.toString.call(f) === '[object AsyncFunction]'; };

  // A check stops here: the script compiled and exports a function. Calling
  // it would need an event it has not got. An async one is refused now,
  // since every run of it would be.
  if (checkOnly) {
    if (isAsync(entry) || (reads && isAsync(reads))) {
      throw new Error('automation scripts must be synchronous: remove async/await');
    }
    return '';
  }

  // The inputs phase: ask the inputs export what to read, and hand it back.
  // CoDNA reads the sources outside the sandbox and calls the default export
  // with the answers in a second run.
  if (ctx.phase === 'inputs') {
    if (!reads) {
      hostInputs('null');
      return '';
    }
    var asked = reads({
      event: freeze(ctx.event || {}),
      doc: doc,
      actor: freeze(ctx.actor || null),
      recipient: freeze(ctx.recipient || null),
      codna: codna,
      state: freeze(ctx.state || {}),
    });
    if (asked && typeof asked.then === 'function') {
      throw new Error('automation scripts must be synchronous: remove async/await');
    }
    if (asked !== null && asked !== undefined && (typeof asked !== 'object' || Array.isArray(asked))) {
      throw new Error('inputs must return an object, each of its fields a source(name, request)');
    }
    hostInputs(stringify(asked || {}));
    return '';
  }

  var result = entry({
    event: freeze(ctx.event || {}),
    doc: doc,
    actor: freeze(ctx.actor || null),
    recipient: freeze(ctx.recipient || null),
    codna: codna,
    actions: actions,
    inputs: freeze(ctx.inputs || {}),
    state: freeze(ctx.state || {}),
  });

  // A returned promise cannot be awaited: there is no event loop here, and
  // pretending otherwise would mean actions queued after the host had already
  // read them. Saying so is better than silently dropping half the run.
  if (result && typeof result.then === 'function') {
    throw new Error('automation scripts must be synchronous: remove async/await');
  }
  return '';
})()
`
