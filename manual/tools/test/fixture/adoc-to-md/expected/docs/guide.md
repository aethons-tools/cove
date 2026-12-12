---
summary: Every construct the converter knows, in one page (guide.md).
read_when: You test the converter.
owns: the constructs
prereqs: markdown-books.md for the format
tier: leaf
updated: 2026-12-11
---
# The guide

<!-- A line comment, which neither build publishes. -->
This page's sections: [The packages](#the-packages), [the model](#the-model), and [The model](#the-model).
The format is [the old format page](markdown-books.md),
and serving is [Flags](usage/serve.md#flags).
A literal `xref:guide.adoc[]` stays as code, and so does `it's`.
The passthrough &lt;b>bold&lt;/b> stays as text, and **bold** and _italic_ convert.
Its inline anchor is on no heading.

<!--
A block comment
over two lines.
-->

## The packages

:::note

A note, with a [link](markdown-books.md).

:::

:::note

A delimited note.

:::

**💡 TIP**\
A tip stays as text.

## The model

Released
: What the latest release does.

Next
: What `main` does,
over two lines.

Goal
: 
* a list as the definition
* stays for a person

```asciidoc
ifdef::internal[]
// not a comment: it's code
endif::[]
```

```mermaid alt="A request passes the gate"
flowchart LR
  A --> B
```

A paragraph with an id but no heading.

## Tables

| Name | What |
| --- | --- |
| `a` | The first. |
| `b` | The second, with [serving](usage/serve.md). |

| Name | What |
| --- | --- |
| list | * one * two |

:::change{id=COV-572}

## A changed section

The whole section is goal's change.

### Its subsection

Still in the change.

:::

## After the change

:::change{id=COV-572}

A changed paragraph.

:::

::change{id=COV-572}

Unknown {nope} attribute — and a “quoted” word.
