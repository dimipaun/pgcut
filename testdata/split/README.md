# Statement splitter fixtures

Every runtime splits a diff's SQL into statements the same way. Each case is a pair:
`<name>.sql` is the input, and `<name>.out` is the expected statements, each one
trimmed, without its terminating `;`, separated by a line that is exactly `-- pgcut:next`.
Comments and blank text between statements are not statements; comments inside one are kept.
