package main

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/ashish10alex/xf/internal/backend/cmdrun"
	"github.com/ashish10alex/xf/internal/backend/dataform"
	"github.com/ashish10alex/xf/internal/config"
	"github.com/ashish10alex/xf/internal/dataformapi"
	"github.com/ashish10alex/xf/internal/gcpauth"
)

// initKeys are the settings xf init saves, in the order it shows them.
var initKeys = []string{config.KeyProdCompilerOptions, config.KeyDefaultBranch, config.KeyDataformRepo, config.KeyDataformLocation}

// runInit sets a Dataform project up for its team: it works out the
// settings they share, and saves them to .xf/config.json (ADR 0056).
func runInit(args []string) error {
	fs := flag.NewFlagSet("xf init", flag.ContinueOnError)
	force := fs.Bool("force", false, "replace an existing .xf/config.json rather than add to it")
	yes := fs.Bool("yes", false, "don't ask: save what the flags give and what was found, as without a terminal")
	release := fs.String("release-config", "", "take the prod settings from the release configuration `name`")
	pf := addProjectFlags(fs)
	sf := addSettingFlags(fs, append([]string{config.KeyDataformBin}, initKeys...)...)
	commandUsage(fs, "xf init [flags]", `Works out the settings a Dataform project's team shares, shows where each
came from, and asks before it saves them to .xf/config.json at the project
root. Commit the file. They are:

  prodCompilerOptions  where prod builds, which xf impact, xf cost and xf
                       check compare with: from the Dataform repository's
                       release configuration, else it asks
  defaultBranch        origin's default branch (origin/HEAD)
  dataformRepo         the origin remote's name, when GCP has it
  dataformLocation     the region that repository is in

What it can't work out it names, with why, and saves the rest. It only reads
from GCP. Your own ~/.config/xf/config.json isn't copied into the file.

An existing file is kept: only the keys it lacks are added. --force replaces
it.

Without a terminal, in CI, or with --yes it asks nothing. It then saves a
prod setting only from --prod-compiler-options ('' when the default targets
are prod) or --release-config, never one it only found, and says so.

exit codes:
  0  saved, or you answered no, or an existing file was kept as it is:
     nothing was missing, or nothing could be worked out to add to it.
     Settings left unset are named and don't change the code
  1  an error, or nothing to save where there is no file yet or --force is
     to replace it; nothing is saved, and an existing file stays`)
	if help, err := parseArgs(fs, args); help || err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("unexpected arguments: %v (see xf init --help)", fs.Args())
	}
	root, name, err := pf.find()
	if err != nil {
		return err
	}
	if err := requireDataform("xf init", root, name); err != nil {
		return err
	}
	// The file the team shares takes nothing from the user's own, which
	// can name another project's prod; only the dataform binary is read.
	sf.noProject = true
	settings, err := sf.load(root)
	if err != nil {
		return err
	}
	s := &initSetup{root: root, force: *force, release: *release, given: map[string]string{},
		look: newRepoLookup(root, "", settings), in: bufio.NewReader(os.Stdin), out: os.Stdout, progress: os.Stderr,
		ask: !*yes && interactive() && os.Getenv("CI") == "" && !gcpauth.InCI(os.Getenv)}
	for _, k := range initKeys {
		if settings.Sources[k] == "--"+config.Flags[k] {
			s.given[k] = settings.Get(k)
		}
	}
	fs.Visit(func(f *flag.Flag) {
		if f.Name == "release-config" && *release == "" {
			err = errors.New("--release-config needs a name")
		}
	})
	if err != nil {
		return err
	}
	return s.run(context.Background())
}

// initSetup is one xf init.
type initSetup struct {
	root  string
	force bool
	// release is --release-config, and given the settings flags by key.
	release string
	given   map[string]string
	look    *repoLookup
	// ask says someone is there to answer.
	ask bool
	in  *bufio.Reader
	// out gets what was found and the questions, progress what it waits for.
	out, progress io.Writer

	// existing are the keys the file sets already, which stay.
	existing map[string]string
	// found are the settings it may save, by key.
	found map[string]initValue
	// notes are lines under what was found.
	notes []string
	// project is the GCP project looked in, "" when that wasn't needed.
	project string
}

// initValue is a setting xf init worked out, or why it couldn't.
type initValue struct {
	value string
	known bool
	// from says where value came from, or why there is none.
	from string
	// hint is what sets it, where there is none.
	hint string
}

// errStopped is stdin ending at a question: nothing is saved.
var errStopped = errors.New("stopped")

func (s *initSetup) run(ctx context.Context) error {
	err := s.setUp(ctx)
	if errors.Is(err, errStopped) {
		s.printf("\nNothing saved.\n")
		return nil
	}
	return err
}

func (s *initSetup) printf(format string, args ...any) { _, _ = fmt.Fprintf(s.out, format, args...) }

func (s *initSetup) setUp(ctx context.Context) error {
	path := filepath.Join(s.root, config.ProjectFile)
	_, statErr := os.Stat(path)
	hasFile := statErr == nil
	s.existing, s.found = map[string]string{}, map[string]initValue{}
	if hasFile && !s.force {
		keys, err := config.ReadKeys(path)
		if err != nil {
			return fmt.Errorf("%w (fix it, or --force replaces it)", err)
		}
		s.existing = keys
	}
	if err := s.checkFlags(); err != nil {
		return err
	}
	if len(s.existing) > 0 {
		s.printf("%s already sets:\n\n", config.ProjectFile)
		tw := s.table()
		for _, k := range config.Keys {
			if v, ok := s.existing[k]; ok {
				_, _ = fmt.Fprintf(tw, "  %s\t%s\n", k, cmp.Or(v, `""`))
			}
		}
		_ = tw.Flush()
		s.printf("\n")
	}
	if len(s.missing()) == 0 {
		s.printf("Nothing is missing. --force replaces the file.\n")
		return nil
	}
	if err := s.findAll(ctx); err != nil {
		return err
	}
	drops, err := s.drops(path)
	if err != nil {
		return err
	}
	for {
		s.show()
		if !s.anyKnown() {
			break
		}
		if drops != "" {
			s.printf("\n--force replaces %s, which also sets: %s\n", config.ProjectFile, drops)
		}
		if !s.ask {
			break
		}
		verb := "Save"
		if len(s.existing) > 0 {
			verb = "Add"
		}
		s.printf("\n%s to %s? [Y/n/edit] ", verb, config.ProjectFile)
		answer, err := s.line()
		if err != nil {
			return err
		}
		switch strings.ToLower(answer) {
		case "", "y", "yes":
		case "e", "edit":
			if err := s.edit(); err != nil {
				return err
			}
			s.printf("\n")
			if drops, err = s.drops(path); err != nil {
				return err
			}
			continue
		case "n", "no":
			return errStopped
		default:
			s.printf("Answer y, n or edit.\n\n")
			continue
		}
		break
	}
	if !s.anyKnown() {
		if hasFile && !s.force {
			s.printf("\nNothing to add; %s is as it was.\n", config.ProjectFile)
			return nil
		}
		return errors.New("nothing to save")
	}
	if err := s.save(); err != nil {
		return err
	}
	if !s.ask {
		s.printf("\n")
	}
	s.printf("Saved. Commit the file so your team uses the same settings.\n")
	if _, set := s.existing[config.KeyProdCompilerOptions]; set || s.found[config.KeyProdCompilerOptions].known {
		s.printf("\nNext, on a branch: xf impact\n")
	} else {
		s.printf("\nprodCompilerOptions is left unset, so the checks compare with the default targets,\nwhich may be dev tables. To set it: xf init --prod-compiler-options=--default-database=<prod project>\n")
	}
	return nil
}

// checkFlags refuses flags that contradict each other or the file, and
// values the file's check would refuse.
func (s *initSetup) checkFlags() error {
	prod := config.KeyProdCompilerOptions
	if _, ok := s.given[prod]; ok && s.release != "" {
		return errors.New("--release-config and --prod-compiler-options both set the prod settings: pass one")
	}
	if _, ok := s.existing[prod]; ok && s.release != "" {
		return fmt.Errorf("%s already sets %s: take the key out to set it from --release-config, or --force replaces the file", config.ProjectFile, prod)
	}
	for _, k := range initKeys {
		v, ok := s.given[k]
		if !ok {
			continue
		}
		if err := checkInitValue(k, v); err != nil {
			return fmt.Errorf("--%s: %w", config.Flags[k], err)
		}
		if old, ok := s.existing[k]; ok && old != v {
			return fmt.Errorf("%s already sets %s to %q: change it there, or --force replaces the file", config.ProjectFile, k, old)
		}
	}
	return nil
}

// checkInitValue says why v can't be saved as key's value.
func checkInitValue(key, v string) error {
	if key == config.KeyProdCompilerOptions {
		_, err := dataform.SplitOptions(v)
		return err
	}
	if v == "" || strings.ContainsAny(v, " \t") {
		return fmt.Errorf("%q isn't a %s", v, map[string]string{config.KeyDefaultBranch: "branch", config.KeyDataformRepo: "repository's name",
			config.KeyDataformLocation: "region"}[key])
	}
	return config.Check(key, v)
}

// missing are the keys the file doesn't set.
func (s *initSetup) missing() []string {
	return slices.DeleteFunc(slices.Clone(initKeys), func(k string) bool { _, ok := s.existing[k]; return ok })
}

func (s *initSetup) anyKnown() bool {
	return slices.ContainsFunc(s.missing(), func(k string) bool { return s.found[k].known })
}

// drops names the keys of the file --force replaces that the new one
// won't have.
func (s *initSetup) drops(path string) (string, error) {
	data, err := os.ReadFile(path)
	if !s.force || errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var old map[string]json.RawMessage
	if json.Unmarshal(data, &old) != nil {
		return "", nil // malformed: why --force was given, perhaps
	}
	return strings.Join(slices.DeleteFunc(slices.Sorted(maps.Keys(old)), func(k string) bool { return s.found[k].known }), ", "), nil
}

// known is key's value from a flag or the file, and where it came from.
func (s *initSetup) known(key string) (value, from string) {
	if v, ok := s.given[key]; ok {
		return v, "--" + config.Flags[key]
	}
	return s.existing[key], config.ProjectFile
}

// findAll works out the keys the file lacks.
func (s *initSetup) findAll(ctx context.Context) error {
	origin := dataformapi.Origin(ctx, s.root)
	if v, from := s.known(config.KeyDefaultBranch); v != "" {
		s.found[config.KeyDefaultBranch] = initValue{value: v, known: true, from: from}
	} else if b := originHead(ctx, s.root); b != "" {
		s.found[config.KeyDefaultBranch] = initValue{value: b, known: true, from: "origin/HEAD"}
	} else if origin == "" {
		s.found[config.KeyDefaultBranch] = initValue{from: "no origin remote", hint: "--default-branch sets it"}
	} else {
		s.found[config.KeyDefaultBranch] = initValue{from: "this clone has no origin/HEAD", hint: "`git remote set-head origin -a` or --default-branch sets it"}
	}
	if err := s.findRepository(ctx, origin); err != nil {
		return err
	}
	if _, ok := s.existing[config.KeyProdCompilerOptions]; ok {
		return nil
	}
	return s.findProd(ctx)
}

// originHead is the branch origin/HEAD names, origin's default one, or ""
// when the clone doesn't say. xf init reads it here and nowhere else.
func originHead(ctx context.Context, dir string) string {
	out, err := cmdrun.Git(ctx, dir, "symbolic-ref", "--quiet", "--short", "refs/remotes/origin/HEAD").Output()
	if err != nil {
		return ""
	}
	return strings.TrimPrefix(strings.TrimSpace(string(out)), "origin/")
}

// findRepository works out the Dataform repository's name and region. A
// name that is only the origin remote's is kept once GCP has it.
func (s *initSetup) findRepository(ctx context.Context, origin string) error {
	repoKey, locKey := config.KeyDataformRepo, config.KeyDataformLocation
	name, nameFrom := s.known(repoKey)
	location, locationFrom := s.known(locKey)
	sure := name != ""
	if !sure {
		name, nameFrom = dataformapi.RepoNameFromURL(origin), "the origin remote's name"
	}
	s.found[repoKey] = initValue{value: name, known: name != "" && (sure || location != ""), from: nameFrom}
	s.found[locKey] = initValue{value: location, known: location != "", from: locationFrom}
	if name == "" {
		s.found[repoKey] = initValue{from: "no origin remote to name it after", hint: "--dataform-repo sets it"}
	}
	if location != "" {
		return nil
	}
	unknown := func(why string) {
		s.found[locKey] = initValue{from: why, hint: "--dataform-location sets it"}
		if !sure {
			s.found[repoKey] = initValue{from: why, hint: "--dataform-repo and --dataform-location set it"}
		}
	}
	if name == "" {
		s.found[locKey] = initValue{from: "no repository to look up", hint: "--dataform-location sets it"}
		return nil
	}
	_, _ = fmt.Fprintf(s.progress, "looking for Dataform repository %q…\n", name)
	project, found, err := s.look.locations(ctx, name)
	s.project = project
	if err != nil {
		unknown(err.Error())
		return nil
	}
	if len(found) > 1 && s.ask {
		s.printf("Dataform repository %q is in more than one region of %s:\n\n", name, project)
		i, err := s.pick(found, "Which one? Its number or name, or \"skip\" to leave it unset: ")
		if err != nil {
			return err
		}
		if i < 0 {
			unknown("skipped")
			return nil
		}
		found = found[i : i+1]
	}
	if len(found) != 1 {
		unknown(notOnePlace(name, project, found).Error())
		return nil
	}
	if !sure {
		s.found[repoKey] = initValue{value: name, known: true, from: nameFrom + ", found in " + project}
	}
	s.found[locKey] = initValue{value: found[0], known: true, from: "looked up in " + project}
	return nil
}

// findProd works out prodCompilerOptions: from a flag, from the
// repository's release configurations, or from the user. Without one of
// them to say which is prod it stays unset.
func (s *initSetup) findProd(ctx context.Context) error {
	key := config.KeyProdCompilerOptions
	if v, ok := s.given[key]; ok {
		s.found[key] = initValue{value: v, known: true, from: "--" + config.Flags[key]}
		return nil
	}
	releases, disabled, why := s.releases(ctx)
	if s.release != "" {
		i := slices.IndexFunc(releases, func(r dataformapi.ProdRelease) bool { return r.Name == s.release })
		switch {
		case i >= 0:
			s.take(releases[i])
			return nil
		case why != "":
			return fmt.Errorf("--release-config %s: %s", s.release, why)
		case slices.Contains(disabled, s.release):
			return fmt.Errorf("--release-config %s: that release configuration is disabled", s.release)
		}
		return fmt.Errorf("--release-config %s: the repository has %s", s.release, cmp.Or(releaseNames(releases), "no release configuration in use"))
	}
	if why == "" && len(releases) == 0 {
		why = "the repository has no release configuration"
		if len(disabled) > 0 {
			why = "the repository's release configurations are disabled (" + strings.Join(disabled, ", ") + ")"
		}
	}
	if !s.ask {
		switch len(releases) {
		case 0:
			s.found[key] = initValue{from: why, hint: "--prod-compiler-options sets it"}
		case 1:
			s.found[key] = initValue{from: fmt.Sprintf("release configuration %q has %s, but nobody said it is prod", releases[0].Name, cmp.Or(releases[0].Options, "the default targets")),
				hint: fmt.Sprintf("--release-config=%s saves it", releases[0].Name)}
		default:
			s.found[key] = initValue{from: "release configurations " + releaseNames(releases) + ", and nobody said which is prod", hint: "--release-config picks one"}
		}
		return nil
	}
	if len(releases) == 1 {
		s.take(releases[0])
		return nil
	}
	if len(releases) == 0 {
		s.printf("Where do prod runs build? xf can't tell from a release configuration: %s.\n", why)
		return s.askProd("")
	}
	s.printf("The repository has %d release configurations. Which one is prod?\n\n", len(releases))
	rows := make([]string, len(releases))
	names := make([]string, len(releases))
	for i, r := range releases {
		names[i] = r.Name
		rows[i] = r.Name + "\t" + r.GitCommitish + "\t" + cmp.Or(r.Options, "the default targets")
	}
	i, err := s.pickRow(rows, names, "Its number or name, \"none\" to say where prod is yourself, or \"skip\" to leave it unset: ", "none")
	if err != nil {
		return err
	}
	switch i {
	case pickOther:
		return s.askProd("")
	case pickSkip:
		s.found[key] = initValue{from: "skipped"}
	default:
		s.take(releases[i])
	}
	return nil
}

// releases are the repository's release configurations in use, the names
// of the disabled ones, and why there are none to read.
func (s *initSetup) releases(ctx context.Context) (releases []dataformapi.ProdRelease, disabled []string, why string) {
	repo, location := s.found[config.KeyDataformRepo], s.found[config.KeyDataformLocation]
	if !repo.known {
		return nil, nil, repo.from
	}
	if !location.known {
		return nil, nil, location.from
	}
	_, _ = fmt.Fprintln(s.progress, "reading its release configurations…")
	releases, disabled, err := s.look.releases(ctx, repo.value, location.value)
	if err != nil {
		return nil, nil, "its release configurations can't be read: " + err.Error()
	}
	return releases, disabled, ""
}

// take makes release configuration r the prod settings.
func (s *initSetup) take(r dataformapi.ProdRelease) {
	from := fmt.Sprintf("release configuration %q", r.Name)
	s.found[config.KeyProdCompilerOptions] = initValue{value: r.Options, known: true, from: from}
	if len(r.NoFlag) > 0 {
		s.notes = []string{fmt.Sprintf("%s also sets %s, which dataform compile has no flag for: left out, so prod may differ from what xf compiles.", from, strings.Join(r.NoFlag, ", "))}
	}
}

func releaseNames(releases []dataformapi.ProdRelease) string {
	names := make([]string, len(releases))
	for i, r := range releases {
		names[i] = r.Name
	}
	return strings.Join(names, ", ")
}

// askProd asks where prod builds. Enter keeps current, the options as they
// stand, or with none of them skips.
func (s *initSetup) askProd(current string) error {
	key := config.KeyProdCompilerOptions
	def := "skip"
	if s.found[key].known {
		def = cmp.Or(current, "default")
	}
	s.printf("  a GCP project  prod builds there, e.g. acme-prod\n  default        the default targets%s are prod\n  skip           leave it unset\n  --flag=…       other flags of dataform compile, e.g. --default-database=acme-prod --vars=env=prod\n", s.inProject())
	for {
		s.printf("Prod project [%s]: ", def)
		answer, err := s.line()
		if err != nil {
			return err
		}
		if answer == "" {
			if s.found[key].known {
				return nil
			}
			answer = def
		}
		v, err := prodAnswer(answer)
		if err != nil {
			s.printf("  %v\n", err)
			continue
		}
		s.found[key], s.notes = v, nil
		s.printf("\n")
		return nil
	}
}

// gcpProjectID is a GCP project's ID, with an organisation's domain before
// it in old ones.
var gcpProjectID = regexp.MustCompile(`^([a-z0-9.-]+:)?[a-z][a-z0-9-]{4,28}[a-z0-9]$`)

// prodAnswer reads an answer to where prod builds.
func prodAnswer(answer string) (initValue, error) {
	switch {
	case strings.EqualFold(answer, "skip") || answer == "-":
		return initValue{from: "skipped"}, nil
	case strings.EqualFold(answer, "default"):
		return initValue{known: true, from: "your answer"}, nil
	case strings.HasPrefix(answer, "--"):
		if _, err := dataform.SplitOptions(answer); err != nil {
			return initValue{}, err
		}
		return initValue{value: answer, known: true, from: "your answer"}, nil
	case gcpProjectID.MatchString(answer):
		return initValue{value: "--default-database=" + answer, known: true, from: "your answer"}, nil
	}
	return initValue{}, fmt.Errorf("%q isn't a GCP project ID (lower case letters, digits and hyphens), default or skip", answer)
}

// inProject is the default project in brackets, when it is known.
func (s *initSetup) inProject() string {
	project := s.project
	if names, err := dataform.ReadWorkflowNames(s.root); project == "" && err == nil {
		project = names.Project
	}
	if project == "" {
		return ""
	}
	return " (" + project + ")"
}

// edit asks for each key the file lacks, with what was found to keep.
func (s *initSetup) edit() error {
	s.printf("\nEnter keeps a value, - leaves it unset.\n\n")
	for _, k := range s.missing() {
		if k == config.KeyProdCompilerOptions {
			if err := s.askProd(s.found[k].value); err != nil {
				return err
			}
			continue
		}
		label := map[string]string{config.KeyDefaultBranch: "Base branch", config.KeyDataformRepo: "Dataform repository", config.KeyDataformLocation: "Its region"}[k]
		for {
			current := s.found[k]
			shown := "unset"
			if current.known {
				shown = current.value
			}
			s.printf("%s [%s]: ", label, shown)
			answer, err := s.line()
			if err != nil {
				return err
			}
			if answer == "-" {
				s.found[k] = initValue{from: "skipped"}
			} else if answer != "" {
				if err := checkInitValue(k, answer); err != nil {
					s.printf("  %v\n", err)
					continue
				}
				s.found[k] = initValue{value: answer, known: true, from: "your answer"}
			}
			break
		}
	}
	return nil
}

// line reads an answer; stdin ending is errStopped.
func (s *initSetup) line() (string, error) {
	line, err := s.in.ReadString('\n')
	if line = strings.TrimSpace(line); err != nil && line == "" {
		return "", errStopped
	}
	return line, nil
}

// What pickRow returns for an answer that is no row.
const (
	pickSkip  = -1
	pickOther = -2
)

// pick asks for one of options by its number or name; pickSkip for none.
func (s *initSetup) pick(options []string, question string) (int, error) {
	return s.pickRow(options, options, question, "")
}

// pickRow is pick for rows of a table, whose names are names. other is an
// answer that gives pickOther.
func (s *initSetup) pickRow(rows, names []string, question, other string) (int, error) {
	tw := s.table()
	for i, r := range rows {
		_, _ = fmt.Fprintf(tw, "  %d\t%s\n", i+1, r)
	}
	_ = tw.Flush()
	s.printf("\n")
	for {
		s.printf("%s", question)
		answer, err := s.line()
		if err != nil {
			return 0, err
		}
		// A name first: a release configuration can be called 2.
		i := slices.Index(names, answer)
		if n, err := strconv.Atoi(answer); i < 0 && err == nil && n >= 1 && n <= len(rows) {
			i = n - 1
		}
		switch {
		case i >= 0:
			s.printf("\n")
			return i, nil
		case strings.EqualFold(answer, "skip"):
			s.printf("\n")
			return pickSkip, nil
		case other != "" && strings.EqualFold(answer, other):
			s.printf("\n")
			return pickOther, nil
		}
	}
}

func (s *initSetup) table() *tabwriter.Writer { return tabwriter.NewWriter(s.out, 0, 0, 3, ' ', 0) }

// show prints what was found and where it came from, then what wasn't and
// why.
func (s *initSetup) show() {
	missing := s.missing()
	has := func(k string) bool { return slices.Contains(missing, k) && s.found[k].known }
	var rows, unset [][2]string
	row := func(label string, cells ...string) { rows = append(rows, [2]string{label, strings.Join(cells, "\t")}) }
	if k := config.KeyProdCompilerOptions; has(k) {
		v := s.found[k]
		project, flags := prodParts(v.value)
		switch {
		case v.value == "":
			row("Prod project", "the default targets"+s.inProject(), v.from)
		case project == "":
			row("Prod flags", flags, v.from)
		default:
			row("Prod project", project, v.from)
			if flags != "" {
				row("Prod flags", flags, v.from)
			}
		}
	}
	if k := config.KeyDefaultBranch; has(k) {
		row("Base branch", s.found[k].value, s.found[k].from)
	}
	repo, location := s.found[config.KeyDataformRepo], s.found[config.KeyDataformLocation]
	switch {
	case has(config.KeyDataformRepo) && has(config.KeyDataformLocation):
		from := repo.from
		if repo.from != location.from && !strings.Contains(repo.from, "found in") {
			from += ", " + location.from
		}
		row("Repository", repo.value, location.value+", "+from)
	case has(config.KeyDataformRepo):
		row("Repository", repo.value, repo.from)
	case has(config.KeyDataformLocation):
		row("Region", location.value, location.from)
	}
	for _, k := range missing {
		v := s.found[k]
		// With no repository there is no region: one line says both.
		noRepo := slices.Contains(missing, config.KeyDataformRepo) && !repo.known
		if v.known || k == config.KeyDataformLocation && noRepo {
			continue
		}
		why := v.from
		if v.hint != "" {
			why += " (" + v.hint + ")"
		}
		unset = append(unset, [2]string{map[string]string{config.KeyProdCompilerOptions: "Prod project", config.KeyDefaultBranch: "Base branch",
			config.KeyDataformRepo: "Repository", config.KeyDataformLocation: "Region"}[k], why})
	}
	if len(rows) > 0 {
		s.printf("Found these settings for %s:\n\n", cmp.Or(repo.value, filepath.Base(s.root)))
		tw := s.table()
		for _, r := range rows {
			_, _ = fmt.Fprintf(tw, "  %s\t%s\n", r[0], r[1])
		}
		_ = tw.Flush()
	}
	if len(unset) > 0 {
		if len(rows) > 0 {
			s.printf("\n")
		}
		s.printf("Left unset:\n\n")
		tw := s.table()
		for _, r := range unset {
			_, _ = fmt.Fprintf(tw, "  %s\t%s\n", r[0], r[1])
		}
		_ = tw.Flush()
	}
	for _, n := range s.notes {
		s.printf("\nNote: %s\n", n)
	}
}

// prodParts splits prodCompilerOptions into the prod project and the other
// flags.
func prodParts(options string) (project, flags string) {
	args, err := dataform.SplitOptions(options)
	if err != nil {
		return "", options
	}
	project, _ = prodProject(options)
	var rest []string
	for i := 0; i < len(args); i++ {
		switch {
		case project != "" && args[i] == "--default-database":
			i++
		case project != "" && strings.HasPrefix(args[i], "--default-database="):
		default:
			rest = append(rest, args[i])
		}
	}
	return project, dataform.JoinOptions(rest)
}

// save writes the settings found in one step: into the file, or with
// --force in place of it.
func (s *initSetup) save() error {
	values := map[string]string{}
	for _, k := range s.missing() {
		if v := s.found[k]; v.known {
			values[k] = v.value
		}
	}
	_, err := config.SetProjectKeys(s.root, values, s.force)
	return err
}
