---
id: ROOT/configuration/credentials
conventions: [labels-are-in-sentence-case, short-lists-are-quiet-grids, add-from-the-bottom-of-the-list, errors-show-at-the-field]
---

# Credentials

A **credential** is a secret that Jam uses for agents,
such as the token a [destination](../concepts/destination.md) applies upstream.
The config repo names credentials but never holds their values:
Jam reads the values from its **secret stores**,
such as a file on the Jam's host or Google Secret Manager.
Under **Config › Credentials**,
you see every credential Jam needs and where its value comes from,
and you can add or replace a value in a store that allows it.
Jam never shows a value,
not even to you.

![The Credentials page](../images/credentials-list.png)

Credentials are not part of the config repo:
a value you save here is used at once,
on any branch.
Most uses need no restart;
**Read at start** marks the ones that do.

## Stores

The **Stores** list shows the stores Jam asks for a value,
in the order it asks them:

Name
: The store's name, set by the person who runs the Jam.

Kind
: **File**, a protected file on the Jam's host,
or **Google Secret Manager**.

Where
: The file's path,
or the Google Cloud project and the prefix of the secrets' names.

Writable
: Whether you can save values to the store from this page.
A file is never writable here:
the person who runs the Jam edits it on the host.

Status
: **OK**, or the store's problem,
such as a file that doesn't load
or a project that refuses Jam's access.
The same problem shows on the [dashboard](dashboard.md#the-health-tab).
**File not found** means the file doesn't exist:
Jam treats it as an empty store, not a problem,
and a later store in the list can supply its values.

You can't change the stores here:
they are set where the Jam runs.

## The credentials list

The **Credentials** list has one row for each credential that the config
or the Jam's server settings name:

Name
: The credential's name, as the config uses it.

Status
: **OK** when a store has a value;
**Missing** when no store has one,
so whatever uses it fails,
except for the subscription pool's credential,
which the pool supplies from its accounts, not a store,
so it works though it shows **Missing**;
**Failing** when a store couldn't be read;
**Unused** for a value you added that nothing uses yet.

Store
: The store that supplies the value:
the first store in the **Stores** list that has it.

Updated
: When the value was last changed, and its version in the store.

Used by
: The destinations, roles, connections, and specs that name it.
Click one to open it.

A credential that Jam reads only when it starts,
such as the database password,
shows **Read at start**:
a new value reaches it only when the Jam restarts.

## Add or replace a value

You can save a value only to a writable store,
and only for a credential that the config names:
the credentials of the Jam's server settings,
such as the database password,
stay with the person who runs the Jam,
and their rows have no **Set value**.

![Replacing a value](../images/credentials-set.png)

To replace a value,
click **Set value** on the credential's row,
paste the value,
choose the **Store**,
and click **Save value**.
**Store** offers only the store that supplies the value,
so saving never moves a credential to another store.
A credential that the file supplies has no **Set value**.
The value field never shows what you typed,
and Jam doesn't send the value back.
Jam adds the value as a new version
and uses it from the credential's next use.
The old version stays in the store,
so you can go back to it in Google Cloud.

To add a credential before you use it,
use the **+ new credential** row at the bottom of the list:
type its **Name**,
choose the **Store**,
paste the **Value**,
and click **Add credential**.
A name can have letters, digits, `-` and `_`.
The new row shows **Unused** until the config names it.
Then add the destination or role that uses it on a branch
([Editing on a branch](config-branches.md)),
and merge.

To delete a value,
delete it in Google Cloud.

:::internal
## Notes for the team

* Stores are the `secret-stores:` list in the serve config;
  without it, one `file` store named `local` at `credentials-file`.
* The lookup order, the refresh rules and the store interface:
  `metafore/books/architecture/usage/jam/secret-stores.md`;
  the page's API and what the console may write: `ui-credentials.md`.
* The file's format and which names are demanded:
  `metafore/books/architecture/usage/jam/credentials.md`.
* Saves are audited with the name, the store and the version, never the value.
* Prototype: [](../attachments/credentials-prototype.html).
:::
