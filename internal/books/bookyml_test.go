package books

import (
	"reflect"
	"testing"
)

func TestNavFilesAndBookTitle(t *testing.T) {
	b := Book{Name: "jam", Config: []byte("name: jam\ntitle: Jam manual\nnav: [nav.md, more/nav.md]\n")}
	if got := NavFiles(b); !reflect.DeepEqual(got, []string{"nav.md", "more/nav.md"}) {
		t.Errorf("NavFiles = %q", got)
	}
	if BookTitle(b) != "Jam manual" {
		t.Errorf("BookTitle = %q", BookTitle(b))
	}
	bare := Book{Name: "arch", Config: []byte("name: arch\n")}
	if got := NavFiles(bare); !reflect.DeepEqual(got, []string{"nav.md"}) || BookTitle(bare) != "arch" {
		t.Errorf("bare book: NavFiles = %q, BookTitle = %q", got, BookTitle(bare))
	}
	broken := Book{Name: "help", Config: []byte("title: [\n")}
	if got := NavFiles(broken); !reflect.DeepEqual(got, []string{"nav.md"}) || BookTitle(broken) != "help" {
		t.Errorf("broken book.yml: NavFiles = %q, BookTitle = %q", got, BookTitle(broken))
	}
}
