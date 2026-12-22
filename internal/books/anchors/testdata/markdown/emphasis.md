Each release has *ship notes* and a tag.
It ships on **Fridays**, _not_ __Mondays__ and ~~never~~ ~Sundays~.

Nested ***both*** and *a **b** c* and **a *b* c** and *foo**bar**baz*.
Intraword foo*bar*baz and foo_bar_baz and snake_case_name.
Unmatched *open and close* * and ** alone ** and _a*b_c*.
Rule of three *foo**bar* and ***strong** emph*.

See [a link](http://x.com "Title") and [plain](</a b>) and ![an image](i.png).
Refs [foo][bar], [bar][], [bar], [Bar  Baz], ![img][bar] and [nope][none].
[link with *emphasis* in](u) and [nested [brackets]](u) and [[outer]](u).
Autolinks <http://x.com> and <me@x.com> and www.x.com and https://x.com/a.
Entities &amp; &copy; &#35; &#x22; &bogus; and escapes \* \_ \[ \\ \a.
Code `a *b* c` and ``a ` b`` and ` x ` and `  ` here.
HTML <span class="x">b</span> and <!-- c --> and <br/>.
Hard break with spaces  
and with backslash\
and soft
  indented.

[bar]: http://bar.test "Bar"
[bar  baz]: <http://baz.test>

Text :mf-change[with *emphasis*]{req=A id=1} and *em :mf-insert{req=A id=2} ph*.
A [link :mf-change[here]{req=A id=3}](u) and :mf-change[[x](u) y]{req=A id=4}.

# Heading with *emphasis* and [a link](u) #

| a *b* | `c` |
|---|---|
| [d](u) | **e** |

Term *one*
: Description *two*
