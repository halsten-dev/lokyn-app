// Package engine contains all the processing logic for the application.
package engine

const (
	PROJECT_DIR_NAME  string = ".lokyn"
	PROJECT_FILE_NAME string = "lokynproj.json"
)

type Key string
type Keys []Key
type Var string
type Lang string

type DiscoveredKeys []DiscoveredKey

func (k DiscoveredKeys) ContainsKey(key Key) bool {
	for _, v := range k {
		if v.Key == key {
			return true
		}
	}

	return false
}

func (k DiscoveredKeys) KeyIndex(key Key) int {
	for i, v := range k {
		if v.Key == key {
			return i
		}
	}

	return -1
}

type DiscoveredVars []DiscoveredVar

func (v DiscoveredVars) ContainsVar(varName Var) bool {
	for _, v := range v {
		if v.Var == varName {
			return true
		}
	}

	return false
}

func (v DiscoveredVars) VarIndex(varName Var) int {
	for i, v := range v {
		if v.Var == varName {
			return i
		}
	}

	return -1
}

type DiscoveredKey struct {
	// Key holds the key found in source files of the project.
	Key Key

	// Err will hold the error message if the key was invalid for example.
	// Useful to report problems to the user.
	Err error

	// IsPlural holds the fact that the key was used as a plural key.
	IsPlural bool

	// IsCreatedByUser holds the fact that this key was created by the user in the reconciliation screen.
	IsCreatedByUser bool

	// Uses holds every place where the key is written in the source files.
	Uses []Location
}

// DiscoveredVar identifies an unresolved expression, not an exported key.
// Var is a stable scope-aware ID; Expression is its human-readable source text.
type DiscoveredVar struct {
	Var        Var
	Expression string
	File       string // Relative to the scanned project root.
	Scope      string
	Line       int // Display only; never part of the persisted identity.
	IsPlural   bool
	Err        error // Conflicting singular/plural uses or invalid discovery.
	Uses       []Location
}

type VariableStatus string

const (
	VariableUnresolved VariableStatus = "unresolved"
	VariableLinked     VariableStatus = "linked"
	VariableIgnored    VariableStatus = "ignored"
	// VariableReview is a link or ignore decision that may have been made for
	// other code. Until the user confirms it, its links stay active.
	VariableReview VariableStatus = "review"
)

type Project struct {
	LocationPath string
	ExportDir    string
	// MainLanguage     Lang
	ManagedLanguages []Lang

	// VarsKeysLink holds every know variables and their linked keys.
	VarsKeysLink map[Var]Keys
	// Ignoring must be explicit; an empty link list is unresolved.
	VarsIgnored map[Var]bool
	// VarsFingerprint holds the Fingerprint of the code each link or ignore
	// decision was made for. Decisions made in the CLI have none.
	VarsFingerprint map[Var]string `json:",omitempty"`

	// storedLocation is the LocationPath of the project file, which in memory is
	// replaced by the absolute opened folder. It is written back so that a
	// committed project file does not change from one checkout to another.
	storedLocation *string
}

type LangKeyMap map[Lang]map[Key]Translation

type KeyLangMap map[Key]map[Lang]Translation

type Translation struct {
	Key        Key
	Lang       Lang
	OneValue   string
	OtherValue string
	IsPlural   bool
	// Extra holds the plural forms other than one and other, under the names
	// written in the file so they can be written back unchanged.
	Extra map[string]string
}

type TranslationData struct {
	Project Project
	Data    KeyLangMap
}
