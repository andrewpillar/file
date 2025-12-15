# file

file is a simple library that builds on top of [io/fs][] from the Go standard
library to provide a simple abstraction for file storage.

[io/fs]: https://pkg.go.dev/io/fs

* [Quickstart](#quickstart)
* [File Store](#file-store)
* [Composition](#composition)

## Quickstart

file exports the `file.Store` interface. This interface allows abstracting away
the backend for storing files. This library comes with two implementations of
this interface, one for storing files on disk, and another for storing files
over SFTP.

Below is an example HTTP handler for file uploads,

```go
package main

import (
    "crypto/sha256"
    "net/http"

    "github.com/andrewpillar/file"
    "github.com/andrewpillar/file/disk"
)

const defaultMaxMemory int64 = 32 << 20

func UploadHandler(path string) http.HandlerFunc {
    store := disk.New(path)
    store = file.HashStore(disk, sha256.New)

    return func(w http.ResponseWriter, r *http.Request) {
        if err := r.ParseMultipartForm(defaultMaxMemory); err != nil {
            // Handle error.
        }

        hdrs, ok := r.MultipartForm.File["upload"]

        if !ok {
            // Handle error.
        }

        tmp, err := file.New("upload", hdrs[0].Open())

        if err != nil {
            // Handle error.
        }

        // file.New will store the file in TMPDIR if it's too big to store in
        // memory, so make sure we remove it afterwards.
        defer file.Cleanup(tmp)

        if _, err := store.Put(tmp); err != nil {
            // Handle error.
        }
        w.WriteHeader(http.StatusNoContent)
    }
}
```

In the above example a handler for uploading files is implemented. This creates
a new `file.Store` for storing files on disk via `disk.New` which is given the
location on disk. Then, this store is given to `file.HashStore` which will store
files against their SHA256 content hash.

In the body of the handler itself, we call `file.New` which turns a given
`io.ReadCloser` into an `fs.File` which can then be put into the store. There is
a deferred call to `file.Cleanup` which will delete the file if it was stored
on disk as a temporary file from the `file.New` call.

Finally, we store the file on disk via `store.Put`.

This library allows for lots of flexibility when it comes to working with files
because of the `file.Store` interface that operates on the `fs.File` interface.
This means additional storage backends can be developed, along with different
file representations.

## File Store

The core of this library is in the `file.Store` interface. This interface wraps
6 methods,

* [Store.Open][]
* [Store.Put][]
* [Store.Stat][]
* [Store.Sub][]
* [Store.ReadDir][]
* [Store.Remove][]

[Store.Open]: https://pkg.go.dev/github.com/andrewpillar/file#Store.Open
[Store.Put]: https://pkg.go.dev/github.com/andrewpillar/file#Store.Put
[Store.Stat]: https://pkg.go.dev/github.com/andrewpillar/file#Store.Stat
[Store.Sub]: https://pkg.go.dev/github.com/andrewpillar/file#Store.Sub
[Store.ReadDir]: https://pkg.go.dev/github.com/andrewpillar/file#Store.ReadDir
[Store.Remove]: https://pkg.go.dev/github.com/andrewpillar/file#Store.Remove

the above methods means that the `file.Store` also implements the following
interfaces from the standard library,

* [fs.FS][]
* [fs.SubFS][]
* [fs.ReadDirFS][]
* [fs.StatFS][]

[fs.FS]: https://pkg.go.dev/io/fs#FS
[fs.SubFS]: https://pkg.go.dev/io/fs#SubFS
[fs.ReadDirFS]: https://pkg.go.dev/io/fs#ReadDirFS
[fs.StatFS]: https://pkg.go.dev/io/fs#StatFS

## Composition

Store composition allows you to combine multiple stores on top of one another.
This can be used to change how the file is stored in the backend. For example, a
limit can be placed on the size of the files that are stored via the
[LimitedStore][].

```go
store := disk.New(".")
store = file.LimitedStore(store, 5<<20)
```

With the above example the disk store is passed to the LimitedStore which will
limit the files that can be put in the backend to 5MB. If any file exceeds this
then an error will be returned.

[LimitedStore]: https://pkg.go.dev/github.com/andrewpillar/file#LimitedStore
