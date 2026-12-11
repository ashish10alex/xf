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
		line     int
		endLine  int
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
			name:     "github single line",
			repo:     gh,
			ref:      "feat/orders",
			path:     "definitions/orders.sqlx",
			line:     42,
			expected: "https://github.com/owner/repo/blob/feat/orders/definitions/orders.sqlx#L42",
		},
		{
			name:     "github same start and end line",
			repo:     gh,
			ref:      "main",
			path:     "a.sql",
			line:     10,
			endLine:  10,
			expected: "https://github.com/owner/repo/blob/main/a.sql#L10",
		},
		{
			name:     "github line range",
			repo:     gh,
			ref:      "main",
			path:     "definitions/orders.sqlx",
			line:     10,
			endLine:  25,
			expected: "https://github.com/owner/repo/blob/main/definitions/orders.sqlx#L10-L25",
		},
		{
			name:     "github enterprise escapes spaces and hash",
			repo:     ghe,
			ref:      "feat/a b",
			path:     "my dir/file #1.sqlx",
			line:     5,
			expected: "https://ghe.example.com/org/repo/blob/feat/a%20b/my%20dir/file%20%231.sqlx#L5",
		},
		{
			name:     "github directory ignores line",
			repo:     gh,
			ref:      "main",
			path:     "definitions",
			line:     5,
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
			name:     "gitlab single line",
			repo:     gl,
			ref:      "main",
			path:     "definitions/orders.sqlx",
			line:     7,
			expected: "https://gitlab.example.com/group/sub/proj/-/blob/main/definitions/orders.sqlx#L7",
		},
		{
			name:     "gitlab line range uses dash without second L",
			repo:     gl,
			ref:      "main",
			path:     "definitions/orders.sqlx",
			line:     10,
			endLine:  25,
			expected: "https://gitlab.example.com/group/sub/proj/-/blob/main/definitions/orders.sqlx#L10-25",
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
			line:     3,
			expected: "https://gitlab.example.com/group/sub/proj/-/blob/0123456789abcdef0123456789abcdef01234567/README.md#L3",
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := FileURL(tc.repo, tc.ref, tc.path, tc.line, tc.endLine, tc.dir); got != tc.expected {
				t.Errorf("FileURL() = %q, want %q", got, tc.expected)
			}
		})
	}
}
