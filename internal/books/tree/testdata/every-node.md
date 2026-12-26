# Every node

Intro with *em*, **strong**, `code`, ~~strike~~, a [book link](every-node.md), a [URL link](https://example.com "Example"), :internal[internal words], :c[a directive]{k=v}, a hard\
break, a soft
break, a footnote[^1] and an inline <name> tag.

A run with two marks: **[bold link](https://x)** and a title link [](every-node.md).

A book link whose fragment matches no heading: [x](every-node.md#gone).

## Second level

### Third level

> A quote.

- tight one
- [x] a checked task
- [ ] an open task
-

* ```go
  fmt.Println("in an item")
  ```

* loose one

* loose two

3. third
4. fourth

| Left | Center | Right |
| :--- | :----: | ----: |
| a | b | c |
| d | e | f |

```go
package main
```

```
plain
```

```mermaid alt="A flow"
graph TD
  A --> B
```

![A screenshot](img/shot.png)

![](img/bare.png)

:::note
A note.
:::

:::internal
Only for the team.
:::

Term one
Term two
: The description.

---

<!-- a raw html comment -->

[^1]: The footnote.
