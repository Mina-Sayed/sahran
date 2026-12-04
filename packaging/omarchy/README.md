# Sahran for Omarchy (development prototype)

A native Omarchy 4.5+ bar widget for Sahran. It polls the installed CLI every five seconds and opens the existing dashboard on click. It uses fixed command arguments and requires no elevated privileges. This prototype has not yet been validated on Omarchy.

## Dependencies

- Omarchy with the Quattro shell and Quickshell
- Sahran installed and its user service running

## Local development

From the Sahran repository root:

```sh
dir="$HOME/.config/omarchy/plugins/io.github.mina-sayed.sahran"
mkdir -p "$dir"
cp packaging/omarchy/{manifest.json,BarWidget.qml,README.md,LICENSE} "$dir/"
omarchy plugin validate "$dir"
qmllint -I "$OMARCHY_PATH/shell" "$dir/BarWidget.qml"
omarchy-shell shell rescanPlugins
omarchy plugin list
```

Enable and position the widget using the Omarchy plugin and bar management tools. Verify horizontal and vertical layouts, service offline behavior, click-to-open, reload, disable and removal before publishing.

Remove it with `omarchy plugin remove io.github.mina-sayed.sahran`. The daemon is independent and remains installed. For marketplace submission, move this folder's files into a dedicated public repository root after runtime validation. Do not claim marketplace approval before it is granted.
