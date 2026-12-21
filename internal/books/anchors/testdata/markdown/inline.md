Text :mf-insert{req=A id=1} and :mf-change[old *text*]{req=A id=2} here.

Words:mf-insert{req=A id=3} and a::mf-insert{req=A id=4} and \:mf-insert{req=A id=5}
and \::mf-insert{req=A id=6} too.

A label :mf-change[with [nested] brackets and \] escapes]{req=A id=7} and
:mf-change[spanning
two lines]{req=A id=8} and :mf-change[]{req=A id=9} and :mf-change[ spaced ]{req=A id=10}.

Code `:mf-insert{req=A id=11}` and ``a ` :mf-insert{req=A id=12}`` and `unclosed :mf-insert{req=A id=13}.

HTML <span title=":mf-insert{req=A id=14}">:mf-insert{req=A id=15}</span> and <!-- :mf-insert{req=A id=16} -->.

A [link :mf-insert{req=A id=17}](http://x.test/:mf-insert{req=A id=18}) and <http://x.test/:a> and https://x.test/:mf-x.

Attributes :mf-insert{#7 req=A} :mf-insert{.a .b req=A id=19} :mf-insert{req=A id="2
0"} :mf-insert{req=A id=21 bad=<} :mf-insert{req=&quot;A id=22}.

Names :mf-[x]{req=A id=1} :mf-x_[y] :9lives[z] :mf-insert:mf-insert{req=A id=23}.

Nested :mf-change[outer :mf-change[inner `code ]`]{req=B id=1} end]{req=A id=24}.

*Emphasis :mf-insert{req=A id=25}* and **strong :mf-change[x]{req=A id=26}**.

# Heading :mf-insert{req=A id=27} #

Setext :mf-insert{req=A id=28}
---
