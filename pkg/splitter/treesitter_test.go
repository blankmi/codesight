package splitter

import "testing"

func TestGetLanguage(t *testing.T) {
	supported := []string{
		"go", "typescript", "tsx", "javascript", "jsx", "python", "java", "rust",
		"c", "cpp", "c++", "cc", "cxx", "Go", "PYTHON",
	}
	for _, name := range supported {
		if GetLanguage(name) == nil {
			t.Errorf("GetLanguage(%q) = nil, want a tree-sitter language", name)
		}
	}

	for _, name := range []string{"", "ruby", "markdown", "unknown"} {
		if GetLanguage(name) != nil {
			t.Errorf("GetLanguage(%q) != nil, want nil for an unsupported language", name)
		}
	}
}

// Every language name LanguageFromExtension returns for a grammar-backed
// source extension resolves to a grammar, so extension-based callers can feed
// the result straight to GetLanguage.
func TestLanguageFromExtensionResolvesToGrammar(t *testing.T) {
	for _, ext := range []string{".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".java", ".rs", ".c", ".h", ".cpp", ".cc", ".cxx", ".hpp", ".hxx"} {
		language := LanguageFromExtension(ext)
		if GetLanguage(language) == nil {
			t.Errorf("GetLanguage(LanguageFromExtension(%q) = %q) = nil", ext, language)
		}
	}
}

func TestLanguageFromExtension(t *testing.T) {
	tests := []struct {
		ext  string
		want string
	}{
		{".go", "go"},
		{".ts", "typescript"},
		{".tsx", "tsx"},
		{".py", "python"},
		{".java", "java"},
		{".rs", "rust"},
		{".c", "c"},
		{".cpp", "cpp"},
		{".unknown", ""},
	}

	for _, tt := range tests {
		got := LanguageFromExtension(tt.ext)
		if got != tt.want {
			t.Errorf("LanguageFromExtension(%q) = %q, want %q", tt.ext, got, tt.want)
		}
	}
}
