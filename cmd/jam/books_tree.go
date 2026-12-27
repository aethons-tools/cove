package main

import (
	"flag"
	"fmt"
	"io"
	"strings"

	"github.com/aethons-tools/cove/internal/cli"
	"github.com/aethons-tools/cove/internal/jam"
	"github.com/aethons-tools/cove/internal/jam/adminclient"
)

// booksAdminFlags are the flags every operator books subcommand takes, as
// `jam standing` does; client builds the admin client once they're parsed.
type booksAdminFlags struct {
	app, adminURL, token, project *string
}

func addBooksAdminFlags(fs *flag.FlagSet, stderr io.Writer) booksAdminFlags {
	return booksAdminFlags{
		app:      fs.String("app", defaultApp, "settings/token profile"),
		adminURL: fs.String("admin-url", "", "Jam admin API URL (overrides the app's settings)"),
		token:    fs.String("token", adminTokenEnv(stderr), "operator token (env: JAM_ADMIN_TOKEN)"),
		project:  fs.String("project", "", "project name (default: "+jam.DefaultProject+")"),
	}
}

func (f booksAdminFlags) client(stderr io.Writer) *adminclient.Client {
	adminURL := firstNonEmpty(*f.adminURL, loadSettings(*f.app).AdminURL, defaultAdminURL)
	return adminclient.New(adminURL, resolveToken(*f.app, *f.token, stderr))
}

// cmdBooksSwitch is `jam books switch`: it moves a project's books onto the
// block model (books.md, "The block model"). Without --apply it only reports.
// It exits 0 when the conversion is clean or switched, 1 on error problems or
// a failure, and 2 on usage.
func cmdBooksSwitch(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("books switch", flag.ContinueOnError)
	af := addBooksAdminFlags(fs, stderr)
	apply := fs.Bool("apply", false, "store the conversion (default: a dry run)")
	pos, code, ok := cli.ParseFlags(fs, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) != 0 {
		fmt.Fprintln(stderr, "jam books switch: unexpected argument", pos[0])
		return 2
	}
	if err := validateApp(*af.app); err != nil {
		fmt.Fprintln(stderr, "jam books switch:", err)
		return 2
	}
	rep, err := af.client(stderr).SwitchBooks(firstNonEmpty(*af.project, jam.DefaultProject), *apply)
	for _, p := range rep.Problems {
		fmt.Fprintf(stdout, "%s %s: %s\n", p.Level, p.Code, p.Message)
	}
	if err != nil {
		if rep.Project != "" { // a 409 with its report
			fmt.Fprintf(stdout, "%d pages, %d requests, %d edits; not switched\n", rep.Pages, rep.Requests, rep.Edits)
		}
		fmt.Fprintln(stderr, "jam:", err)
		return 1
	}
	end := "dry run, nothing stored"
	if rep.Switched {
		end = "switched"
	}
	fmt.Fprintf(stdout, "%d pages, %d requests, %d edits; %s\n", rep.Pages, rep.Requests, rep.Edits, end)
	for _, p := range rep.Problems {
		if p.Level == "error" {
			return 1 // the conversion has errors: an apply would be refused
		}
	}
	return 0
}

// cmdBooksPutBook is `jam books put-book`: it stores one book's settings. It
// sends only the flags given, so a flag left out keeps the stored value;
// --label "" and --internal-areas "" clear theirs.
func cmdBooksPutBook(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("books put-book", flag.ContinueOnError)
	af := addBooksAdminFlags(fs, stderr)
	folder := fs.String("folder", "", "the book's folder")
	name := fs.String("name", "", "the book's name")
	title := fs.String("title", "", "the book's title")
	label := fs.String("label", "", "the page-label prefix, ending in / (\"\" clears it)")
	public := fs.Bool("public", false, "publish the book (--public=false withdraws it)")
	areas := fs.String("internal-areas", "", "comma-separated areas the export strips (\"\" clears them)")
	pos, code, ok := cli.ParseFlags(fs, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) != 0 {
		fmt.Fprintln(stderr, "jam books put-book: unexpected argument", pos[0])
		return 2
	}
	if *folder == "" {
		fmt.Fprintln(stderr, "jam books put-book: --folder is required")
		return 2
	}
	if err := validateApp(*af.app); err != nil {
		fmt.Fprintln(stderr, "jam books put-book:", err)
		return 2
	}
	b := jam.BookPut{Folder: *folder}
	fs.Visit(func(f *flag.Flag) {
		switch f.Name {
		case "name":
			b.Name = name
		case "title":
			b.Title = title
		case "label":
			b.Label = label
		case "public":
			b.Public = public
		case "internal-areas":
			list := []string{}
			for _, a := range strings.Split(*areas, ",") {
				if a = strings.TrimSpace(a); a != "" {
					list = append(list, a)
				}
			}
			b.InternalAreas = &list
		}
	})
	out, err := af.client(stderr).PutBook(firstNonEmpty(*af.project, jam.DefaultProject), b)
	if err != nil {
		fmt.Fprintln(stderr, "jam:", err)
		return 1
	}
	fmt.Fprintf(stdout, "stored book %s (%s)\n", out.Folder, out.Title)
	return 0
}

// cmdBooksPublish is `jam books publish`: it publishes a public book's export
// to the project's books-export branch on GitHub; with --dry-run it reads the
// export instead and sends nothing. It exits 0 on success, 1 on a refusal or
// failure, and 2 on usage.
func cmdBooksPublish(args []string, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("books publish", flag.ContinueOnError)
	af := addBooksAdminFlags(fs, stderr)
	folder := fs.String("folder", "", "the book's folder")
	dry := fs.Bool("dry-run", false, "read the export and publish nothing")
	pos, code, ok := cli.ParseFlags(fs, args, stdout, stderr)
	if !ok {
		return code
	}
	if len(pos) != 0 {
		fmt.Fprintln(stderr, "jam books publish: unexpected argument", pos[0])
		return 2
	}
	if *folder == "" {
		fmt.Fprintln(stderr, "jam books publish: --folder is required")
		return 2
	}
	if err := validateApp(*af.app); err != nil {
		fmt.Fprintln(stderr, "jam books publish:", err)
		return 2
	}
	c, project := af.client(stderr), firstNonEmpty(*af.project, jam.DefaultProject)
	if *dry {
		exp, err := c.BookExport(project, *folder)
		if err != nil {
			fmt.Fprintln(stderr, "jam:", err)
			return 1
		}
		fmt.Fprintf(stdout, "%d pages, %d files; dry run, nothing published\n", len(exp.Pages), len(exp.Files))
		return 0
	}
	asset, pages, err := c.PublishBook(project, *folder)
	if err != nil {
		fmt.Fprintln(stderr, "jam:", err)
		return 1
	}
	fmt.Fprintf(stdout, "published %s: %d pages\n", asset, pages)
	return 0
}

// cmdBooks is `jam books`: the operator's switch, put-book and publish
// (books.md, "The block model").
func cmdBooks(args []string, _ cli.Globals, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, "jam books: expected switch|put-book|publish")
		return 2
	}
	switch args[0] {
	case "switch":
		return cmdBooksSwitch(args[1:], stdout, stderr)
	case "put-book":
		return cmdBooksPutBook(args[1:], stdout, stderr)
	case "publish":
		return cmdBooksPublish(args[1:], stdout, stderr)
	}
	fmt.Fprintf(stderr, "jam books: unknown subcommand %q: expected switch|put-book|publish\n", args[0])
	return 2
}
