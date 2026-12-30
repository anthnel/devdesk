# Files

`:files` (alias `:fs`) browses the whole filesystem. It opens in your home
directory and lists directories first, with size and modification date.

## Keys

| Key | Does |
|---|---|
| `→` | Enter the selected directory |
| `←` / `esc` | Go to the parent directory |
| `enter` | Open the file in the [viewer](../explanation/viewer.md) |
| `N` | Create a directory or an empty file; nothing is overwritten |
| `D` | Delete, recursively for a directory, after a confirmation that defaults to No |
| `Y` | Copy the absolute path |
| `/` | Filter by name |
| `ctrl+r` | Read the directory again |

A filesystem root and your home directory cannot be deleted. Dot entries follow
`app.show_hidden_files`, as in the workspaces view.

## Picking a path in a form

Some form fields take a path (workspaces directory, log file, a scanner's binary
or rules file, a local template directory). They carry a marker after their
label. Press `enter` on one to open this view as a picker:

- `enter` chooses the selected entry; when a directory is asked for, the first
  row, `.`, is the directory being browsed;
- `N` creates the destination;
- `esc` closes the picker without changing the field.
