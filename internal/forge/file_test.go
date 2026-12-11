package forge

import "testing"

func TestFileURL(t *testing.T) {
	gh := RepoAt(GitHub, "github.com", "owner/repo")
	ghe := RepoAt(GitHub, "ghe.example.com", "org/repo")
	gl := RepoAt(GitLab, "gitlab.example.com", "group/sub/proj")

	cases := []struct {
		name     string
		repo     Repo
		ref      string
		path     string
		dir      bool
		expected string
	}{
		{
			name:     "github file",
			repo:     gh,
			ref:      "main",
			path:     "definitions/orders.sqlx",
			expected: "https://github.com/owner/repo/blob/main/definitions/orders.sqlx",
		},
		{
			name:     "github branch with slash",
			repo:     gh,
			ref:      "feat/orders",
			path:     "definitions/orders.sqlx",
			expected: "https://github.com/owner/repo/blob/feat/orders/definitions/orders.sqlx",
		},
		{
			name:     "github enterprise escapes spaces and hash",
			repo:     ghe,
			ref:      "feat/a b",
			path:     "my dir/file #1.sqlx",
			expected: "https://ghe.example.com/org/repo/blob/feat/a%20b/my%20dir/file%20%231.sqlx",
		},
		{
			name:     "github directory",
			repo:     gh,
			ref:      "main",
			path:     "definitions",
			dir:      true,
			expected: "https://github.com/owner/repo/tree/main/definitions",
		},
		{
			name:     "github root directory",
			repo:     gh,
			ref:      "main",
			path:     "",
			dir:      true,
			expected: "https://github.com/owner/repo/tree/main",
		},
		{
			name:     "gitlab file",
			repo:     gl,
			ref:      "feat/orders",
			path:     "df/definitions/orders.sqlx",
			expected: "https://gitlab.example.com/group/sub/proj/-/blob/feat/orders/df/definitions/orders.sqlx",
		},
		{
			name:     "gitlab directory",
			repo:     gl,
			ref:      "main",
			path:     "definitions/reporting",
			dir:      true,
			expected: "https://gitlab.example.com/group/sub/proj/-/tree/main/definitions/reporting",
		},
		{
			name:     "detached commit sha",
			repo:     gl,
			ref:      "0123456789abcdef0123456789abcdef01234567",
			path:     "README.md",
			expected: "https://gitlab.example.com/group/sub/proj/-/blob/0123456789abcdef0123456789abcdef01234567/README.md",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FileURL(tc.repo, tc.ref, tc.path, tc.dir); got != tc.expected {
				t.Errorf("FileURL() = %q, want %q", got, tc.expected)
			}
		})
	}
}
