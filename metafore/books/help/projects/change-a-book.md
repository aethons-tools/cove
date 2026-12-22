---
conventions: [labels-are-in-sentence-case, one-layout-for-viewing-and-editing, errors-show-at-the-field, markdown-shows-formatted]
---

# Changing a project's books

To change a project's books, you write a **request** on the page itself:
you pick the text to change and type the new text,
and the page shows your change in place, marked.
Your team reviews the request, an approver approves it,
and the change becomes part of the books when it's built.
For what books and requests are, see [Books](../concepts/books.md).

![A request in edit mode on a page of the books](images/books-edit.png)

## Start a request

1. In the **Books** tab, click **New request**, next to the list of planned changes.
2. In **Ticket**, pick the ticket the change is for.
   The request takes the ticket's id, such as `COV-1000`,
   and its discussion happens on that ticket.
3. In **Title**, say what the change is,
   and in **Changelog**, write the one line the books' changes list shows.
4. Click **Create**.

The new request is a _draft_, and the page shows it.
To open a request someone else started, pick it from the list of planned changes.

## Edit a request

1. With the request shown, click **Edit** in the request panel.
   The page becomes editable, as it looks, with the request's changes in place.
2. Change the page as you would in a word processor:
   type, delete, and use the toolbar for headings, lists, links, tables, and images.
   Team-only notes show in a frame labeled **Team only**, and you edit them in place.
   Each part you add or change gets a bar beside it, and each part you delete stays as a struck-through copy.
   To put a part back as it was, click its **Undo**.
3. Optional: Some parts of a page, such as diagrams, show locked.
   To change one, click its **Edit source**, and edit its Markdown.
4. Optional: To add a page, open the menu of a page in the table of contents, and click **Add page**.
   To take a page out, click **Remove page** in the same menu.
5. Click **Save**.

Jam works out what you changed and marks it on the page, down to the words:
changed text in orange, added text in green, and removed text struck through in red.
A problem shows on the part that has it,
and **Save** stays off until there are none.
If someone else saved the request while you were editing it,
Jam asks you to reload it and make your edit again.

Text that another open request already changes shows locked, marked with that request's change.
To change it too, click **Write after** on it:
the other request's text becomes part of your page, ready to edit,
and your request waits until the other one is built.

## Propose and approve it

When the request says what you want, click **Propose**.
Jam asks the project's reviewer for a review on the request's ticket.
You can keep editing a proposed request.

If you're one of the project's approvers, read the request on the page and the review on its ticket,
then click **Approve**.
**Approve** stays off while the request has a problem that keeps it from being read.
Editing an approved request takes it back to _proposed_, to be approved again.

After approval, your team plans and builds the change.
When your team finishes building it, the request's text becomes the page, and the request closes as _applied_.
If your project keeps no copy of its books in a repository,
an approver can click **Apply** to make the change part of the books at once.

## Drop a request

To drop a request, click **Remove** in the request panel.
The page goes back to its text without the request.
You can remove your own draft;
only an approver can remove a request after it's proposed.

:::internal
## Notes for the team

* Editor: `web/app/src/books/edit/` (`metafore/books/architecture/usage/jam/books-view.md`, "Editing").
* Lifecycle, rights, and the tools: `metafore/books/architecture/usage/jam/books-lifecycle.md`.
* Screenshot: `images/books-edit.png`, :mf-change[from the prototype until the editor ships.]{req=COV-938 id=12}
* Prototype: [](../attachments/books-edit-prototype.html).
:::
