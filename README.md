# Lokyn App

A desktop app for the translations of programs that use
[Lokyn](https://github.com/halsten-dev/lokyn), the localisation library for Go. It
finds the texts in your code, shows which ones lack a translation, and writes the
translation files. It replaces the command-line tool LokynCLI.

![The list of keys with the texts of one key](docs/images/keys.png)

## Install

Lokyn App runs on Linux. There are packages for Windows and macOS too, but nobody has
tried them by hand yet, so **these two are not supported so far**.

Take the package for your system from the
[releases](https://github.com/halsten-dev/lokyn-app/releases):

- **Linux:** a `.deb`, `.rpm` or `.pkg.tar.zst` package, or an AppImage, for 64-bit PCs.
  The packages need GTK 4.14 or later and WebKitGTK 6.0, which Ubuntu 24.04 and Debian 13
  have, and ask your system to install them. The app draws with OpenGL.
- **Windows:** the app is not signed, so Windows warns you about an unknown publisher.
  Choose *More info*, then *Run anyway*. Only do this with a file from the page above.
- **macOS:** the `.dmg` is for Macs with Apple silicon only, not for those with an Intel
  processor. The app is not signed, and nobody has started it on a Mac yet. macOS may refuse
  it, possibly by calling it damaged, and we do not know whether allowing it in *System
  Settings > Privacy & Security* is enough. If it does not open, build the app yourself.

To build it yourself you need Go 1.26 or later and the Wails tool:

```sh
# On Ubuntu or Debian
sudo apt install build-essential pkg-config libgtk-4-dev libwebkitgtk-6.0-dev libx11-dev

go install github.com/wailsapp/wails/v3/cmd/wails3@v3.2.0
wails3 build      # makes bin/lokyn
wails3 package    # makes the packages for your system, in bin
```

## Your first project

1. Choose **Open folder** and take the folder of your program, or start the app with it:
   `lokyn path/to/program`.
2. If the folder is no Lokyn project yet, enter the folder for the translations and the
   languages. The first language is the main one, which the others are translated from.
3. The keys from your code are in the list. Select one and type its texts, or let DeepL
   fill in what is missing.
4. Choose **Export**. Until then, nothing in your program's folder changes, apart from the
   project file `.lokyn/lokynproj.json`, which is written when you create the project or
   save its settings.

The app reads `.go`, `.ts` and `.tsx` files and notices when they change. It finds the calls
`L`, `P`, `LCtx`, `PCtx` and `Key` of Lokyn, your own functions that pass a key on to them,
and `t`, `tKey` and `tp` in TypeScript. It skips hidden folders, `node_modules`, `dist`,
`bin` and `bindings`.

## The filters

| Filter | What it shows |
| --- | --- |
| All keys | Everything in the code and in the translation files |
| Missing | Keys that lack a text in at least one language |
| New | Keys that the code uses, but that are not in the files yet |
| Unused | Keys in the files that the code does not use. They stay until you remove them |
| Possible renames | An unused key and a new one that look alike. Renaming keeps the texts |
| Expressions | Places where the code does not name the key itself |
| Problems | Keys used both as singular and as plural, or stored as the other one |

## Expressions

In `lokyn.L("Save")` the key is plain to see. In `lokyn.L(status)` the program chooses it
while it runs, and no tool can know every key that `status` may hold. So you list them once
and confirm the list.

![An expression with its code and the keys it can stand for](docs/images/expression.png)

This matters for two reasons. Keys that are not listed get no translation, and your program
then shows them untranslated. And they look unused, although the code needs them. The app
therefore links nothing by itself, and it does not remove unused keys while an expression is
undecided.

Ignore an expression only if its texts need no translation. Keys that only ignored
expressions use look unused too, although the program may need them, so the app says how many
expressions are ignored before you remove anything.

If the code around an expression changes, the app may ask you to check its list again.

## Export

Export writes one file per language into the folder for the translations, such as
`translations/fr.json`, and your decisions about expressions into
`.lokyn/lokynproj.json`. Commit both. Keys are sorted, and a key without any text in a
language is left out of that file. If something needs your attention, such as an undecided
expression, the app tells you first and you decide. If a file was changed outside the app,
for example by a change of branch, you choose between loading it and overwriting it.

## If the app was closed by accident

Texts and decisions that are not exported are also kept in a recovery copy, in your own user
folder and not in the project. After a crash, open the project again and choose **Restore
edits**. The copy is deleted when you export or discard your edits.

## DeepL

Translating needs a key for the DeepL API; one of the free plan is enough. Enter it in the
app's **Settings** and test it there. It is stored in a settings file on your computer, not
encrypted but readable by you only (on Linux `~/.config/lokyn-app/settings.toml`), and never
in a project. The texts that you have translated are sent to DeepL. Read the results:
placeholders such as `%s` and `{{.Name}}` are checked, the meaning is not.

## Coming from LokynCLI

Open the same folder. The project file and the translation files have the same format, and
the language and DeepL key of LokynCLI are taken over on the first start. What differs:

- All steps are in one window, with undo. Opening a project writes nothing.
- Expressions that you linked in LokynCLI have to be checked once. LokynCLI could tie a list
  to the wrong place after the code had moved; the app notices this.
- Links in the very old format, by the text of the expression only, are suggestions now.
- Renamed keys are recognised, and lists of expressions follow a rename.
- Existing translations are only replaced if you say so.
- A file that Go cannot parse no longer stops the scan. The app names it.
- Keys for DeepL's paid plan work too.

The app always uses the folder you open, whatever `LocationPath` in the project file says.
New projects store `"."` there, so that the file can be committed.

## For developers

This repository is a Lokyn project itself: open it in the app to change the app's own texts.
Run `go vet ./...` and `go test -race -timeout 60m ./...` before a commit. `go run
./build/icon` draws the icon.

## License

MIT, see [LICENSE](LICENSE).
