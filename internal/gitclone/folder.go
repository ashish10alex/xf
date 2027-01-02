package gitclone

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/ashish10alex/xf/internal/project"
)

// TakenError is a folder a download can't go to, as something has its name.
type TakenError struct{ Path string }

func (e *TakenError) Error() string { return e.Path + " is there already" }

// maxName bounds a suggested folder's name, well under what file systems take.
const maxName = 100

// FolderName is a folder's name for the repository name, one every file
// system takes. Given its own answer it gives the same.
func FolderName(name string) string {
	name = strings.Map(func(r rune) rune {
		if isControl(r) || strings.ContainsRune(`<>:"/\|?*`, r) {
			return '-'
		}
		return r
	}, strings.ToValidUTF8(name, "-"))
	name = strings.TrimLeft(shorten(name), " .-")
	if name == "" {
		return "dataform"
	}
	if reserved(name) { // con.txt is con to Windows, con-repo.txt isn't
		base, ext, dot := strings.Cut(name, ".")
		name = strings.TrimRight(base, " ") + "-repo"
		if dot {
			name += "." + ext
		}
		name = shorten(name)
	}
	return name
}

// shorten is name within maxName bytes, without the dots and spaces at the
// end that Windows drops.
func shorten(name string) string {
	if len(name) > maxName {
		name = strings.ToValidUTF8(name[:maxName], "")
	}
	return strings.TrimRight(name, " .")
}

// reserved says name is a device's on Windows, whatever its extension.
func reserved(name string) bool {
	base, _, _ := strings.Cut(strings.ToLower(name), ".")
	base = strings.TrimRight(base, " ")
	switch base {
	case "con", "prn", "aux", "nul", "conin$", "conout$":
		return true
	}
	port, com := strings.CutPrefix(base, "com")
	if !com {
		port, com = strings.CutPrefix(base, "lpt")
	}
	return com && utf8.RuneCountInString(port) == 1 && strings.Contains("0123456789¹²³", port)
}

// Suggest is a folder in parent for the repository name that nothing has the
// name of yet: orders, else orders-2 and so on.
func Suggest(parent, name string) string {
	base := filepath.Join(parent, FolderName(name))
	path := base
	for n := 2; n < 1000 && exists(path); n++ {
		path = base + "-" + strconv.Itoa(n)
	}
	return path
}

// exists says something has the name path, a link to nothing too.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return err == nil
}

// Resolve is the folder typed names, absolute and cleaned, with ~ as home.
// A path from where xf was started is refused, as the page doesn't show where
// that is.
func Resolve(home, typed string) (string, error) {
	typed = strings.TrimSpace(typed)
	rest, tilde := strings.CutPrefix(typed, "~")
	tilde = tilde && (rest == "" || os.IsPathSeparator(rest[0]) || rest[0] == '/')
	switch {
	case typed == "":
		return "", errors.New("type the folder to save it in, such as ~/repos/orders")
	case strings.ContainsFunc(typed, isControl):
		return "", errors.New("a folder's name can't have a line break or a tab")
	case tilde && home == "":
		return "", errors.New("xf can't tell which folder is your home folder (~): type the whole path")
	case tilde:
		typed = filepath.Join(home, rest)
	case !filepath.IsAbs(typed):
		return "", fmt.Errorf("type the whole path, or one from your home folder: ~/%s", strings.TrimLeft(filepath.ToSlash(typed), "./"))
	}
	path := project.CanonicalDrive(filepath.Clean(typed))
	if runtime.GOOS == "windows" {
		if err := windowsNames(path[len(filepath.VolumeName(path)):]); err != nil {
			return "", err
		}
	}
	return path, nil
}

// windowsNames says why Windows refuses one of path's names.
func windowsNames(path string) error {
	for _, name := range strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' }) {
		switch {
		case strings.ContainsAny(name, `<>:"|?*`):
			return fmt.Errorf(`Windows has no folder named %s: a name can't have < > : " | ? or *`, name)
		case strings.HasSuffix(name, ".") || strings.HasSuffix(name, " "):
			return fmt.Errorf("Windows has no folder named %q: a name can't end with a dot or a space", name)
		case reserved(name):
			return fmt.Errorf("Windows keeps the name %s for a device: use another", name)
		}
	}
	return nil
}

// CheckFolder says why a download can't go to path, nil when it may. Even an
// empty folder is taken: xf only ever writes to one it made.
func CheckFolder(path string) error {
	if exists(path) {
		return &TakenError{Path: path}
	}
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		fi, err := os.Stat(dir)
		switch {
		case err == nil && fi.IsDir():
			return nil
		case err == nil:
			return fmt.Errorf("%s is a file, not a folder", dir)
		case !errors.Is(err, fs.ErrNotExist):
			return fmt.Errorf("can't read %s: %s", dir, reason(err))
		case exists(dir):
			return fmt.Errorf("%s is a link to a folder that isn't there", dir)
		case filepath.Dir(dir) == dir:
			return fmt.Errorf("%s isn't there", dir)
		}
	}
}

// reason is err without the operation and path the caller's words have.
func reason(err error) string {
	var pe *fs.PathError
	if errors.As(err, &pe) {
		err = pe.Err
	}
	return err.Error()
}

// claim is the folder a download goes to, which it made, with the parents it
// had to make too.
type claim struct {
	path string
	made []madeDir // outermost first, path's last
}

type madeDir struct {
	path string
	// info says which folder it is, nil when that can't be told.
	info fs.FileInfo
}

// identify is what tells the folder at path from another put in its place. On
// Windows a FileInfo reads the folder's ID only when it is first compared, by
// its path, and so would take the other folder's: comparing it with itself
// reads the ID now and keeps it. nil is a folder that can't be told apart,
// which is then never removed.
func identify(path string) (fs.FileInfo, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !os.SameFile(info, info) {
		return nil, nil
	}
	return info, nil
}

// claimFolder makes path, and any parent that isn't there.
func claimFolder(path string) (*claim, error) {
	if err := CheckFolder(path); err != nil {
		return nil, err
	}
	return makeFolder(path)
}

// makeFolder does so after the check. Something may have taken the name since,
// so path itself is always made here: Mkdir fails on anything that has the
// name, and what it made is the download's alone.
func makeFolder(path string) (*claim, error) {
	dirs := []string{path}
	for dir := filepath.Dir(path); !exists(dir) && filepath.Dir(dir) != dir; dir = filepath.Dir(dir) {
		dirs = append(dirs, dir)
	}
	c := &claim{path: path}
	for i := len(dirs) - 1; i >= 0; i-- {
		dir := dirs[i]
		err := os.Mkdir(dir, 0o777)
		if errors.Is(err, fs.ErrExist) {
			if dir != path {
				continue // made by someone else meanwhile: not ours to remove
			}
			_ = c.remove()
			return nil, &TakenError{Path: path}
		}
		var info fs.FileInfo
		if err == nil {
			info, err = identify(dir)
		}
		if err != nil {
			_ = c.remove()
			return nil, fmt.Errorf("can't make the folder %s: %w", dir, errors.New(reason(err)))
		}
		c.made = append(c.made, madeDir{dir, info})
	}
	return c, nil
}

// remove takes away what the download wrote and the parents made for it. A
// folder that is no longer the one made, and a parent something else has been
// put in, stay.
func (c *claim) remove() error {
	var failed error
	for i := len(c.made) - 1; i >= 0; i-- {
		d := c.made[i]
		now, err := os.Lstat(d.path)
		if err != nil {
			continue
		}
		if d.info == nil {
			if d.path == c.path {
				failed = errors.New("xf can't tell whether the folder is the one it made")
			}
			continue
		}
		if !os.SameFile(now, d.info) {
			continue
		}
		if d.path != c.path {
			_ = os.Remove(d.path)
			continue
		}
		if err := os.RemoveAll(d.path); err != nil {
			failed = err
		}
	}
	return failed
}
