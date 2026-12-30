// Files that the browser saves.

// saveFrom has the browser download an address, under the name the server gives, or
// under this one. It goes straight to the disk, whatever its size.
export function saveFrom(address, name = '') {
  const a = document.createElement('a');
  a.href = address;
  a.download = name;
  document.body.append(a);
  a.click();
  a.remove();
}

// saveText saves a text made in the page.
export function saveText(name, text) {
  const address = URL.createObjectURL(new Blob([text], { type: 'text/plain;charset=utf-8' }));
  saveFrom(address, name);
  setTimeout(() => URL.revokeObjectURL(address), 60_000); // some browsers read it later
}
