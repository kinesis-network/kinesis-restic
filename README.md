# kinesis-restic

The container a Kinesis node runs restic in when it saves and restores a
saved volume, and the scripts the node agent runs next to restic.

The image is the stock `restic/restic` image, pinned by digest, plus the
files in `scripts/` at `/ksv/`. Nothing else is added.

This file is the contract between the image and the node agent: what each
script takes, what it gives, and what it keeps.

## Why the scripts exist

restic saves a folder and restores a save onto a folder. A node needs three
things more:

- To know whether the copy changed, without a request to the store
  (`look`, and the stamps that `begin`, `done` and `since` keep).
- To have the copy on the node's disk before it reports a save (`flush`).
- To take another node's save into a copy that an app is writing: only the
  files the other nodes changed, each one whole, and not over what this
  node changed (`settle`, `list`, `staged`, `move`).

The agent runs as a user that cannot read a volume's files. Whatever
touches the files runs in this container.

## The contract with the agent

The agent starts one container a volume from this image, with its own
entrypoint (`tail -f /dev/null`), and runs each command in it with
`docker exec`. It relies on what follows. A change to any of it is a change
to the agent too.

**Paths**

| Path | What |
|---|---|
| `/volume` | The volume's local copy. The agent mounts it there. |
| `/run/ksv` | The stamps and lists. In the container, so a new helper has none. |
| `/volume/.ksv/in` | The staging folder of a take-in. The agent has restic restore into it (`--target`), and keeps `.ksv` out of every save. |
| `/run/ksv/take.patterns` | The agent gives this file to restic (`--include-file`). |
| `/ksv/<name>` | The scripts. Each is executable. |

`restic` and `tail` are on the PATH.

**Environment**

| Variable | Read by | What |
|---|---|---|
| `KSV_VOLUME` | all but `begin`, `done`, `since`, `settle` | The copy. Default `/volume`. Tests set it. |
| `KSV_STAMPS` | all but `flush` | The stamps' folder. Default `/run/ksv`. Tests set it. |
| `KSV_MARGIN` | `begin` | How many seconds early a save notes its start. Default 2. |
| `KSV_LIST` | `list` | The list to write: `take.patterns`, `take.paths`, `take.extra` or `drop.paths`. |

**Scripts**

Every script ends with 0 when it did its work, and with another code when
it did not. What it has to say about a failure is on its error output.

| Script | Input | Prints | Fails when |
|---|---|---|---|
| `look` | | `unsaved` when the copy changed since the `saved` stamp, `moving` when it changed since the last look; one word a line, or nothing | the walk read nothing (no copy, no tools) |
| `begin` | | | the stamps cannot be written |
| `done` | | | no save began |
| `since` | | the `saved` stamp, in seconds | there is no `saved` stamp |
| `flush` | | | the sync failed |
| `settle` | | | no save began |
| `list` | the list, one path a line | `2`: how it reads a list (below) | the list cannot be written |
| `staged` | | what the staging folder has, one path a line, each from that folder's top after a dot (`./a/b`), a NUL byte for a line break in a name as in the lists; then a last line that is a dot alone | the staging folder is a link; the walk failed |
| `move` | | | no save began; a file that was to come is not in the staging folder (`did not come: <path>`, before anything moves); a move or a removal failed |

The comment at the top of each script says what it does and why.

**Stamps and lists** (files in the stamps' folder)

| File | Written by | What |
|---|---|---|
| `saving` | `begin` | When the save that runs, or waits for its answer, began, less the margin. Seconds. |
| `began` | `begin` | The second that save began in. |
| `saved` | `done` | Up to when the copy's changes are saved: `saving`, moved. |
| `look` | `look` | When the node last looked. |
| `taken` | `move`, `done` | What stat says of each path a take-in put in place: change time, inode number, path, and two slashes where the path ends (a path with a line break in a name is more than one line). `look` does not count a path of which stat still says the same. `done` drops the notes below the `saved` stamp. |
| `take.patterns`, `take.paths`, `take.extra`, `drop.paths` | `list` | A take-in's lists. `move` removes them. |
| `drop.now`, `moved`, `moved.dirs` | `move` | Its own working lists, each path with a NUL byte at its end, removed when it ends well. |
| `staged` | `staged` | Its own working list, removed when it ends well. |

**The order of a take-in**

1. `begin`, then `settle`.
2. The agent's own restic runs: a save of the copy as it is, and the two
   lists of differences.
3. `list` three times: `take.patterns` first (it clears what an earlier
   take-in left), then `take.paths` and `drop.paths`.
4. restic restores the files of `take.patterns` into `/volume/.ksv/in`.
5. When a pattern matches more than its path (a name with a line break):
   `staged`, then `list` with `take.extra`, what came and is not to come.
6. `move`, then `flush`.
7. `done`, when the node had no changes of its own.

**Paths in the lists**

- A path is from the copy's top and begins with a slash: `/models/a.bin`.
- One path a line, each line with its line break at the end.
- A name can have any byte but a slash and a NUL byte. A line break in a
  name is a NUL byte in its line: `/a<NUL>b` is the file `a`, line
  break, `b`. Every other byte is written as it is, also one that is no
  UTF-8. `take.patterns` is read by restic and has no NUL byte: the agent
  writes `?` for a line break there, which other names match too, and
  names what came by that and is not to come (`take.extra`). `move`
  removes a folder on `take.extra` with all that is in it, so the agent
  never names a folder that a path to come is in. A folder on
  `take.paths` comes with all that is in it: restic names a file that
  became a folder by its path alone.
- In `drop.paths` a folder comes after what is in it.

**Agents and images of different ages**

The runtime manager names one image to every node, whatever its agent.

- The scripts read every list that an agent could write to the images
  before: one path a line, with no NUL byte. For such an agent nothing
  changes.
- `list` prints `2`. The images before printed nothing, and their `move`
  read a line break in a name as the end of a path. An agent sends a name
  with a line break or a carriage return only to a helper that prints 2 or
  more, and refuses the take-in for any other. A name with bytes that are
  no UTF-8 needs no such care: every image takes those as they are.

## Tests

```
go test ./...
```

The tests run the script files. Two variables change how:

- `HELPER_TOOLS` names a folder with the image's own tools (busybox's). A
  script then runs under that folder's `sh`, with those tools only.
  Without it a script runs by its first line, with the machine's tools.
- `HELPER_SCRIPTS` names the folder with the scripts. Without it the
  repository's `scripts/` are run.

`build.sh` also runs the tests inside the built image, against `/ksv`,
with the image's own tools.

## Build

```
docker build -t kinesis-restic .
```

`build.sh` makes what a node loads. For each CPU type it builds the image,
saves it as a gzip archive that `docker load` reads, and runs the tests
inside the image the archive gives:

| File | What |
|---|---|
| `kinesis-restic-amd64.tar.gz`, `kinesis-restic-arm64.tar.gz` | The image for one CPU type. The archive names no tag: `docker load` prints the image's id. |

The workflow (`.github/workflows/build.yml`) runs the tests and `build.sh`
for a release tag only (below). A pull request and a push to main run
nothing: run `go test ./...` and `./build.sh` before a change is merged.

## Releases

A tag `v<version>` makes a release: the workflow runs the tests and
`build.sh`, and attaches the two archives to a release of that name. When
a test or the build fails, no release is made.

```
git tag v1.0.0 && git push origin v1.0.0
```

A release's files never change. A new image is a new tag.

## How a node gets the image

A node downloads the archive for its CPU type from the release, over
https:

```
https://github.com/kinesis-network/kinesis-restic/releases/download/<tag>/kinesis-restic-<arch>.tar.gz
```

- The runtime manager names the image to a node as one string: the
  archive's address. Its setting has `{arch}` where the CPU type goes, and
  the runtime manager fills in `amd64` or `arm64` for the node that asks:
  `.../releases/download/v1.0.0/kinesis-restic-{arch}.tar.gz`.
- The agent downloads and loads the archive once. From then on it knows
  the image by the id Docker gave it at the load, not by a tag and not by
  a checksum. That is why the archive names no tag and the release has no
  checksum file.
- A new release reaches the nodes when the setting names its tag. A helper
  that runs goes on with the image it was made from until the node makes
  it anew.

The agent runs the scripts by name, so it needs this image: the stock
restic image has none of them.

To try an archive by hand, give the image a name of your own:

```
docker load -i kinesis-restic-amd64.tar.gz    # prints the image's id
docker tag <id> kinesis-restic:dev
```

## Known limits

- A change time is in whole seconds. When the app changes a file in the
  same second in which a take-in put that file in place, the file keeps
  the noted change time and `look` does not count the change. The next
  save of the copy still has it: restic reads the files themselves. The
  node saves a copy at least once an hour, whatever the looks say.
- A folder the other nodes removed stays, empty, when the app on this node
  changed what is in it (added, removed or renamed something) after its
  own save began: the folder is then this node's own change, and is in
  its next save.
- The app can write the staging folder. `move` asks whether a path is
  behind a link just before it removes it (what is not to come, and what
  the other nodes removed). An app that puts a link in a folder's place in
  that moment has the removal go where the link points: into its own copy,
  or the helper's own notes.
- A file with more than one name (a hard link) is judged with the folders,
  before the first path comes or goes: the removal of one name, or a file
  that comes in its place, moves the change time of the others. When the
  app changes such a file while the take-in moves and removes, and the
  other nodes removed it, the change goes with it.

## What the image carries

The image is restic's own: [restic](https://github.com/restic/restic),
under the BSD 2-Clause license, on Alpine Linux, whose packages (BusyBox
among them, under GPL-2.0) and their sources are at
https://pkgs.alpinelinux.org. This repository adds the scripts and nothing
else.

## A new restic

Change the tag and the digest in the `Dockerfile`. The digest is the one of
the multi-arch index:

```
docker buildx imagetools inspect restic/restic:<tag>
```
