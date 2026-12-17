package splitter

import (
	"strings"

	sitter "github.com/tree-sitter/go-tree-sitter"
	tree_sitter_cpp "github.com/tree-sitter/tree-sitter-cpp/bindings/go"
	tree_sitter_go "github.com/tree-sitter/tree-sitter-go/bindings/go"
	tree_sitter_java "github.com/tree-sitter/tree-sitter-java/bindings/go"
	tree_sitter_javascript "github.com/tree-sitter/tree-sitter-javascript/bindings/go"
	tree_sitter_python "github.com/tree-sitter/tree-sitter-python/bindings/go"
	tree_sitter_rust "github.com/tree-sitter/tree-sitter-rust/bindings/go"
	tree_sitter_typescript "github.com/tree-sitter/tree-sitter-typescript/bindings/go"
)

// GetLanguage returns the tree-sitter language for the given name, or nil if unsupported.
func GetLanguage(lang string) *sitter.Language {
	return getLanguage(lang)
}

func getLanguage(lang string) *sitter.Language {
	switch strings.ToLower(lang) {
	case "go":
		return sitter.NewLanguage(tree_sitter_go.Language())
	case "typescript", "tsx":
		return sitter.NewLanguage(tree_sitter_typescript.LanguageTypescript())
	case "javascript", "jsx":
		return sitter.NewLanguage(tree_sitter_javascript.Language())
	case "python":
		return sitter.NewLanguage(tree_sitter_python.Language())
	case "java":
		return sitter.NewLanguage(tree_sitter_java.Language())
	case "rust":
		return sitter.NewLanguage(tree_sitter_rust.Language())
	case "c", "cpp", "c++", "cc", "cxx":
		return sitter.NewLanguage(tree_sitter_cpp.Language())
	default:
		return nil
	}
}

// LanguageFromExtension maps a file extension to a language name.
func LanguageFromExtension(ext string) string {
	switch strings.ToLower(ext) {
	case ".go":
		return "go"
	case ".ts":
		return "typescript"
	case ".tsx":
		return "tsx"
	case ".js":
		return "javascript"
	case ".jsx":
		return "jsx"
	case ".py":
		return "python"
	case ".java":
		return "java"
	case ".rs":
		return "rust"
	case ".c", ".h":
		return "c"
	case ".cpp", ".cc", ".cxx", ".hpp", ".hxx":
		return "cpp"
	case ".rb":
		return "ruby"
	case ".php":
		return "php"
	case ".cs":
		return "csharp"
	case ".swift":
		return "swift"
	case ".kt", ".kts":
		return "kotlin"
	case ".scala":
		return "scala"
	case ".sh", ".bash":
		return "shell"
	case ".yaml", ".yml":
		return "yaml"
	case ".json":
		return "json"
	case ".md":
		return "markdown"
	case ".sql":
		return "sql"
	default:
		return ""
	}
}
