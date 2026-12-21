---
title: A normative page
normative: true
tags:
  - might
---

# Steps

- The author MUST run the linter.
- The author usually runs the linter.
- A step that runs over
  two lines MAY say so on the second.
* A step with no keyword at all.
1. A numbered step SHOULD NOT be vague.
2. A numbered step that might be vague.

Words like `usually`, ``might``, or `try to` in code are fine.
Ideally, prose is plain.

```text
- a fence that might hold anything
```

~~~~
- a tilde fence that might hold anything
~~~~

<!--
- a comment that might hold anything
-->
Text <!-- that might be hidden --> stays.

* * *

    - an indented code block that might hold anything

- A last step MUST stay.

    A paragraph in the item that might be vague.

```text
<!-- a fence that might hold a comment opener
```

Prose after it might be vague.

<!-- a comment --> Text after it might be vague.
<!--
a comment
--> Text after it might be vague.

# A heading
    - code after a heading that might hold anything

```text
x
```
    - code after a fence that might hold anything

- A step MUST run.
# A heading that ends the list

    - code after the list that might hold anything

- A step MUST run.
* * *

    - code after the list that might hold anything

- A step MUST run.

  ## A heading in the item

    A paragraph in the item that might be vague.

- A step MUST run.

  * * *

    A paragraph in the item that might be vague.

- A step with no keyword before a heading.
# A heading that MUST not join the item

* * *
    - code after a break that might hold anything

<!-- a comment -->
    - code after a comment that might hold anything

A setext heading
================
    - code after a heading that might hold anything

Another setext heading
--
    - code after a heading that might hold anything

1. A step MUST run.

  ## A heading that ends the list, not indented to the item's content

      - code after the list that might hold anything

10. A step MUST run.

   Text after the list, not indented to the item's content.

       - code after the list that might hold anything

1. A step MUST run.

   ## A heading in the item

     A paragraph in the item that might be vague.

- A step MUST run.
  1. A nested step MUST run.

  ## A heading in the outer item

    - A nested step in the outer item that might be vague.

Text with a literal <!-- in it MUST run.

<!-- a note -->

It might run.

More <!-- c --> text.

Text with a literal <!-- in it.

```
-->
```

It might run.

Text <!-- a comment
over two lines that might hide --> and might not.

-    A step MUST run.

    10.     A step that might be code.

-      A step MUST run.

  ## A heading in the item

    A paragraph in the item that might be vague.

Text with a literal <!-- in it.
<!-- note --> It might run.
It might also run -->.

Text with a literal <!--
# A heading that might be vague
More text -->.

Text with a literal <!--
- A step that might run.
* * *
Text that might run -->.

- A step MUST run <!-- a note
- A step that might run -->.

Text <!-- a
2. It might -->.

- A step MUST run <!-- a
  3. It might -->.

1. A step MUST run <!-- a
2. A step that might run -->.

Text <!-- a
> It might -->.

Text <!-- a
<div>
It might -->.

> Text <!-- a
It might -->.

> Text <!-- a
2. It might -->.

- > Text <!-- a
  2. It might -->.

> Text
2. A step that runs.

> Text <!-- a
>
> It might -->.

> Text <!-- a
> - It might -->.

> Text <!-- a
> # It might -->.

10. A step MUST run <!-- a
    > It might -->.

10. A step MUST run <!-- a
    <div>
    It might -->.

> Text <!-- a
>     > It might -->.

> # Head <!-- a
> It might -->.

> Text <!-- a
>	- It might -->.

> 10. Text <!-- a
>     # It might -->.

- > Text <!-- a
> It might -->.

-    A step with no keyword before a heading.
     # A heading that MUST not join the item

-    A step MUST run.
     * * *

> - > Text <!-- a
>   > It might -->.

>     Text <!-- a
> It might -->.

> ```
> It might run.
> ```

>     It might run.

- > ```
  > It might run.
  > ```

-    A step MUST run.
         * * *

-    A step MUST run <!-- a
         - It might -->.

> Text <!-- a
> 2. > It might -->.

> > Text <!-- a
> > 2) > It might -->.

- > ```
> It might run.

- A step MUST run.

  > ```
> It might run.

> - ```
>   It might run.
>   ```

>     - > It might run.

> - A step MUST run.
>
>   ```
> It might run.

> - > ```
> > It might run.

> - A step MUST run.
>
>   > ```
> > It might run.

> - > ```
>   > It might run.
>   > ```
