<!-- status: draft -->

# ant vendor

```sh
ant vendor
```

`ant vendor` copies every [package](../guide/packages.md) of the lock into `ant.vendor`, a directory
beside `ant.json`. A project that has it loads its packages from there, with no store, no `git`, and
no network.

## Vendoring a project

A project that uses one package, with the `ant.lock` that [`ant add`](add.md) wrote. `ant vendor`
needs the lock, and prints each package it copies:

```json [ant.json]
{
  "dependencies": {
    "slug": "example.com/slug@2.0.0"
  }
}
```

<!-- test: cmd ant vendor -->

```ant [main.ant]
import "slug" Slug

println(Slug.make("Hello, Ant"))
```

```text
+ example.com/slug 2.0.0
```

The project now holds the package's files, in a directory named by its path, version, and hash:

```text
ant.json
ant.lock
ant.vendor/
  .gitattributes
  example.com/slug@2.0.0-260964d247cea309ee23a2e185b01d8d0930db2c72de74ca0208e00fb57723b3/
    ant.json
    slug.ant
    words.ant
main.ant
```

Commit `ant.vendor` with the project. `ant run`, `ant check`, `ant test`, and your editor then read
every package from it, on any machine.

- The directory is read in place of the store. `ANT_STORE` does not count, and nothing is fetched.
- The layout is the store's: one directory for each line of the lock, so two versions of a package
  are two directories.
- A package that only test files import is copied too.
- A [built-in package](../guide/packages.md#built-in-packages) is part of `ant`, so nothing is
  copied for its line of the lock.

## After a change

Run `ant vendor` after [`ant add`](add.md), [`ant remove`](remove.md), [`ant update`](update.md), or
[`ant lock`](lock.md). It copies the packages that came in and removes those that left. Until then a
program that imports a new package does not load:

```text
ant.lock: example.com/golden 0.3.0 is not in ant.vendor, which stands in for the store of packages here: run ant vendor, which copies it there [missing-module]
```

`ant vendor` needs a lock in date. A missing or stale lock is an error whose message names
`ant lock`.

## Checking the directory

A load trusts `ant.vendor` and does not hash its files again, so a file edited there goes unnoticed.
`ant vendor` checks every package: a directory with the files its hash names is kept, and any other
is written again from the store, which fetches the package first when it lacks it.

So a run that prints nothing is the check, in CI or before a release, that `ant.vendor` holds what
the lock names and nobody edited it.

## Git and Go

`ant vendor` writes `ant.vendor/.gitattributes` at every run, with one line:

```text
* -text -filter -ident -working-tree-encoding
```

Without it, git may change the line endings of a package's files, and a string that spans lines
would differ between machines.

A package that holds a `.gitattributes`, a `.gitignore`, or a `go.mod` gets a warning on standard
error: the first changes how git checks the package out, the second keeps its files out of your
commit, and the third stops [`go:embed`](../guide/embedding.md#packages) from entering it. The
package is copied as it is, since its hash covers those files.

## Commands that walk a directory

`ant check .`, `ant test .`, and `ant fmt .` skip an `ant.vendor` that lies beside a project file,
and so does your editor when it lists the files of a workspace. Name the directory itself to walk
it.

## Exit status

| Exit status | When                                                                                                                                                                           |
| ----------- | ------------------------------------------------------------------------------------------------------------------------------------------------------------------------------ |
| `0`         | `ant.vendor` holds the packages of the lock                                                                                                                                    |
| `1`         | there is no project file, the lock is missing or out of date, a package cannot be fetched or is refused, or the current directory is in the store or in a tree of `ant.vendor` |
| `2`         | the usage is wrong: any argument                                                                                                                                               |

## See also

[Packages](../guide/packages.md), [`ant lock`](lock.md), [`ant add`](add.md),
[Embedding](../guide/embedding.md#packages)
