---
id: ROOT/concepts/books
conventions: [labels-are-in-sentence-case]
---

# Books

A project's **books** are its written description of what it builds:
for Jam's own team, the user manual you're reading and the architecture book.
Jam keeps each project's books, the changes planned to them, and its map,
so you read them in the Jam app, next to the project's tickets.

## Where you read them

The **Books** tab opens the books of the same project that the **Status** tab shows.
On the left is the book's table of contents;
in the middle, the page;
on the right, the page's details:
where it sits on the project's map, the changes planned to it, and its history.

To read another of the project's books, pick it at the top of the table of contents.

## Versions

Each page has two versions:

**Next**
: The page as it is now.

**Goal**
: The page with every planned change in place.
Changed text is orange, added text is green, and removed text is struck through in red.

To see one change on its own, pick it from the list of planned changes.
A planned change is a _request_:
a proposal for the books that your team agrees to before it's built.

::mf-insert{req=COV-899 id=20}

## With the status page

The status page and the books link to each other.
On the status page, **Books** opens the project's books,
and a page named on a ticket opens that page.
On a page, its district opens the status page at that district.

## Who sees them

Only the project's members see its books.
Team-only notes show, marked as team-only.

## Where they come from

:mf-change[A project's books are still written in its repository.
An agent copies them into Jam whenever they change there,
so the Books tab can be a few minutes behind the repository.]{req=COV-899 id=21}
