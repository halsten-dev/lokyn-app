# Lokyn App: design

Status: approved by Halsten on 2026-12-26. One correction since, in Exporting:
plurals without `One` are kept.

Items marked **(call)** were settled by Claude, not by Halsten.

## Intent

Lokyn is a Go localization library. LokynCLI, a terminal program, finds the
translation keys in a project's source, reconciles them with the translation
files, helps translate them and exports JSON. It works but is cumbersome, above
all in its reconciliation step.

Lokyn App is a desktop application that **replaces** LokynCLI. It is meant to be
offered to all Lokyn users: solid, easy for someone who never saw the CLI, and
more productive than the CLI for someone who uses it daily.

## Goals

- Every capability of LokynCLI, in one workspace instead of a sequence of steps.
- Reconciliation that does the obvious work itself and asks only for decisions.
- Great care with dynamic expressions and their key lists: a wrong or missing
  link means untranslated text in the user's running application.
- No silent loss of translations, links or edits.
- Existing `.lokyn` projects open without migration.

## Non-goals

- Keeping LokynCLI in step. Its repository is not changed.
- A command-line or CI mode.
- Translation providers other than DeepL.
- Editing plural forms beyond `One` and `Other`. Others are preserved, see
  Exporting. **(call)**
- Editing source code, including rewriting a renamed key.
- Several projects open at once, collaboration, automatic updates. **(call)**

## Anti-goals

The app has failed, even if every feature works, if it:

- links an expression to a key without the user confirming it;
- lets a key that an unresolved expression may need be deleted as "unused";
- makes the user finish reconciliation before translating.

## Constraints

- Wails **v3.2.0**, pinned, with its Fluid UI toolkit (`pkg/fluidui`). The UI is
  Go drawn on the GPU: no web view and no HTML, CSS or JavaScript.
- Fluid UI is an opt-in experiment in Wails. Its docs call Elements,
  constructors, modifiers, Theme, Skin and Property stable, and Widget and
  Renderer unstable. Use only the stable part unless there is no alternative.
- Wails 3.2.0 requires Go 1.26 or newer. The machine has Go 1.27.5 and
  `wails3` 3.1.0, so the `wails3` tool must be updated to 3.2.0.
- Linux, Windows and macOS. **(call)** Development is on Linux, KDE on Wayland.

## Approaches

| | Upside | Downside |
|---|---|---|
| 1. Shared engine repository used by CLI and app | One set of rules for both tools | Changes the CLI; a third repository |
| 2. App imports the engine from the CLI repository | No new repository | App depends on a terminal program |
| 3. Copy the engine into the app | Quickest; CLI untouched | Two copies can drift apart |

**Picked: 3**, by Halsten, because the app replaces the CLI, so drift does not
matter.

## Structure

Three layers, each depending only on the ones above it:

1. **Engine**, copied from `../LokynCLI/engine` with its tests. Discovery, project
   file, import, export. Standard library only.
2. **Workspace**, new, with no UI import. Holds the open project and every rule
   below: key states, edits, undo, rename and relink suggestions, translation
   jobs, export checks. Fully testable without a window.
3. **UI**, Fluid UI screens only. If the toolkit changes, the impact stays here.

## The workspace screen

```
┌ my-app ▾ ──────────────── Rescan · Translate missing · Export ┐
│ All keys     214 │ Search…            │ welcome_user          │
│ Missing       12 │ ● welcome_user     │ en  Welcome, {{.N}}   │
│ New            5 │   save             │ fr  Bienvenue, {{.N}} │
│ Unused         3 │ ● items (plural)   │ de  (missing)         │
│ Expressions    2 │   cancel           │     [Translate]       │
└──────────────────┴────────────────────┴───────────────────────┘
```

Halsten approved the workspace idea and this arrangement. Visual styling is left
to the builder, with a picture of the first working screen shown for feedback
before the others are built.

- **Filters** with counts: All keys, Missing, New, Unused, Expressions, and
  Problems, which appears only when there are some. **(call)**
- **List** of the filter's keys or expressions, with search.
- **Detail** for the selected item.
- Main actions have keyboard shortcuts, and lists work from the keyboard.

### Key states

- **Missing:** at least one managed language has no value; for a plural key, no
  `One` or no `Other`.
- **New:** found in code or in an active link, but in no translation file.
- **Unused:** in a translation file, but not found in code nor in the links of
  an active, non-ignored expression.
- **Problem:** used as both singular and plural, or its stored type disagrees
  with the code. **(call)** The detail shows both uses. Stored values stay as
  they are until the user picks a type; Export warns.

A key can be both New and Missing.

## Behaviour

### Opening a project

- The start screen has Open folder and recent projects. A folder path given as a
  program argument opens directly, as in the CLI.
- A folder with no `.lokyn/lokynproj.json` offers to create a project: export
  folder (relative to the project) and languages. Both are required, and the
  first language is the main one. Languages are trimmed, non-empty and unique.
- New projects store `LocationPath` as `"."` so the file can be committed.
  Existing files keep their stored value; the app always uses the opened folder
  and, unlike the CLI, does not rewrite the file just by opening it. **(call)**
- Export folder and languages can be edited later in project settings. Removing
  a language stops managing it and does not delete its file. **(call)**

### Scanning

- Scan on opening, on Rescan, and automatically when a `.go`, `.ts` or `.tsx`
  file changes, after a short pause. The CLI's skipped folders and discovery
  rules apply unchanged.
- A rescan never discards unexported edits, the selection or typed text.
- A Go file that does not parse must not fail the scan, as it does today. Use the
  last version that parsed; with none, scan without it. Name the broken file in
  the window, and treat the scan as **incomplete** while any file is broken.
- The engine must also record where each key is used (file and line, all uses).
  It currently does this only for expressions. The key detail lists the uses.

### New and manual keys

- New keys are added automatically and marked New. There is no approval step and
  no way to reject a key that the code uses.
- A New key with no values that disappears from the code disappears silently.
- The user can create a key by hand, singular or plural. Empty and duplicate
  keys are refused. It is not listed as Unused until the project is next opened,
  when the CLI's rule applies. **(call)**

### Unused keys

- Several can be selected and removed together, with undo.
- Unused keys are kept and exported until the user removes them.
- Removal is **locked** while any expression is unresolved or to review, or the
  scan is incomplete, and the window says why.

### Possible renames

- When a New key and an Unused key are similar, or the new one appears where the
  old one was used, suggest a rename. The similarity rule is the builder's;
  prefer missing a rename to suggesting nonsense.
- On confirmation the translations move to the new key, and the old key is
  replaced in every link list. The old key is no longer kept. Undo reverses it.
- The main-language value is replaced by the new key text only when it equalled
  the old key text; other languages keep theirs. **(call)**
- A confirmed rename is allowed while removal is locked, since the values move
  rather than disappear. If an unresolved expression might use the old key, the
  confirmation says so. **(call)**
- Dismissed suggestions stay dismissed until the project is closed. **(call)**

### Dynamic expressions

An expression is unresolved, linked, ignored or **to review**. The last is new.

- The detail shows the expression, its file, line and scope, the surrounding
  code, its singular/plural kind, and its complete key list.
- The key list is edited through search. A key that does not exist yet can be
  linked; it is marked "will be created", with similar existing keys shown.
- Singular/plural conflicts are flagged during editing. Linking a key whose type
  disagrees with the expression cannot be confirmed.
- An expression that the code itself uses as both singular and plural can still be
  linked. It is listed under Problems, Export warns about it, and its keys are
  protected like any linked key. Otherwise the only way out would be to ignore
  it, which would expose its keys to removal. **(call)**
- Link changes apply only when the user confirms them. A linked expression has at
  least one key; ignoring is a separate, explicit action. Reset returns it to
  unresolved. Ignoring keeps the links, inactive.
- **Nothing is linked silently.** Links stored under the CLI's older,
  expression-text format are shown as suggestions, not applied automatically as
  the CLI does. Until confirmed, the expression is unresolved.
- **To review** (chosen by Halsten). The CLI's expression IDs are not reliable: in
  Go they contain a block's position, so adding a loop above moves saved links to
  the wrong expression; in TypeScript all uses of the same text in a file share
  one ID. So each confirmed link or ignore decision also records enough about the
  code it was made for to notice that the expression moved to another block or
  gained a use. When that differs, the expression is "to review", with its key
  list and code side by side, and the user confirms or corrects it.
  - Edits elsewhere, and moves by line number only, must not trigger a review.
  - Until reviewed, its links stay active: keys are exported and never Unused.
    It otherwise counts as unresolved: Export warns and removal is locked. For
    an ignored expression, its stored links are treated as active meanwhile.
  - Decisions made in the CLI have no such record, so each needs one check.
  - The detail lists every use of the expression, not only the first, so the
    engine must record them all.
  - The record is added to `lokynproj.json` as new fields; existing fields keep
    their meaning. The form of the record is the builder's.
- When an expression with links or an ignore decision is no longer found and a
  similar unresolved one appears, show the old list beside the new expression
  and offer to reattach it. The user confirms.
- Stored links whose expression is gone are kept, listed as inactive, and can be
  deleted by the user. They never keep a key alive.

### Translating

- Each managed language has a field, or two (`One`, `Other`) for a plural key.
  Fields accept several lines.
- **Use key as text** copies the key into the main language.
- **Translate** fills one key's other languages from the main one with DeepL. If
  that would replace existing text, ask first; the CLI replaces it silently.
  **(call)**
- **Translate missing** does it for all keys, with progress and Cancel. It keeps
  existing text by default and offers to replace it, as the CLI does. An empty
  main-language value is first filled with the key text, as in the CLI.
- Placeholders such as `{{.N}}` and `%s` must survive translation. If one is
  lost, do not store that result; report the key. **(call)**
- A failure stops the batch, keeps completed work and says what failed. Rate
  limits are retried with increasing delays, instead of a fixed pause. **(call)**
- A finished translation never overwrites text the user edited meanwhile.
- One batch is one undo step.
- Free and Pro DeepL keys both work; the CLI supports only the free address.
  Free keys end in `:fx`. **(call)**

### Exporting and saving

- **Export is the only action that writes to the project folder**, apart from
  creating a project and saving project settings. It writes the translation files
  and the link decisions. **(call)**
- Before writing, it lists unresolved and to-review expressions, problem keys, plural keys with
  `Other` but no `One`, and broken source files. The user can cancel or **export
  anyway**. Missing translations are mentioned as a count.
- The file format is the CLI's: one `<lang>.json` per managed language, sorted
  keys, tab indentation, entries with no text omitted. Unlike the CLI, a plural
  with `Other` but no `One` is written, without `One`, since the library accepts
  it; Export still warns about it. **(call)**
- Import accepts what the Lokyn library accepts: `zero`, `one`, `two`, `few`,
  `many` and `other` in any letter case. The CLI's importer rejects lowercase
  names, which the library's own README uses. Export writes `One` and `Other`,
  and writes any other form back unchanged. The detail shows those forms
  read-only. **(call)**
- Each file is replaced atomically. Existing file permissions are kept; new files
  are not executable, which the CLI's are.
- If a translation or project file changed on disk since it was loaded (a branch
  switch, for example), Export asks: reload, overwrite or cancel. With no
  unexported edits, the app reloads by itself. **(call)**
- Closing the window or changing project with unexported edits asks first.
- Unexported work survives a crash: a recovery draft is kept in the user's own
  state folder, never in the project, and removed after Export or an explicit
  discard. On the next opening the app offers to restore it. If project files
  changed since, it says so and applies the draft over the current files as
  unexported edits. **(call)**
- Undo and redo cover text, key creation and removal, renames, link decisions and
  translation batches, until the project is closed.

### App settings

- DeepL key, with a button that tests it, and app language (English, French,
  German, as in the CLI). The app is itself localized with Lokyn, and every text
  is translatable, including those the CLI hard-codes in English.
- Light and dark follow the system.
- Settings live in the user's config folder under the app's own name, in a file
  only the user can read. On first start, copy the language and DeepL key from
  the CLI's `lokyn-cli/lokyn.toml` if it exists; never modify that file. **(call)**
- The DeepL key is never logged and never written to a project.

## Errors

Every failure names the file, key or service and what to do next. A failed export
or scan leaves the in-memory work intact. An unreadable translation file is named
and the project does not open, so it cannot be overwritten with partial data.

## Testing

- The engine's existing tests move with it and keep passing, except where this
  document changes behaviour. `TestDiscoverProjectUsesSelectedDirectory` and
  `TestDiscoverMovedProjectFromCurrentDirectory` in particular may depend on the
  project file being rewritten on opening; adapt them if so.
- Workspace rules are developed test-first, with DeepL replaced by a local fake.
  The anti-goals each have a test.
- A round trip (open, export with no edits) of a project the CLI exported
  produces identical translation files.
- `wails3 shot` pictures are reviewed for each screen in light and dark, and the
  main flow is exercised in a running window on Linux.
- Windows and macOS are built and tested automatically. Someone must try the app
  by hand on each before that platform is announced as supported.

## Suggested order

1. A small window on the target machine to confirm Fluid UI works there: list,
   multi-line text field, folder dialog, keyboard shortcuts. If one is missing,
   stop and bring it back to Halsten.
2. Engine copy, tolerance of broken files, locations of every key and expression
   use, the review record, plural forms.
3. Workspace rules.
4. Screens: open/create, translate, expressions, unused/renames, settings.
5. Packages for the three systems, published as GitHub releases, unsigned at
   first. **(call)**

## Left to the builder

Package layout, similarity rules, exact shortcuts, watcher library, visual
styling within the approved arrangement, wording, and packaging formats.
