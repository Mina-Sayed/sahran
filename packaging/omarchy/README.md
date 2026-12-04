# Sahran for Omarchy

Native Quattro bar-widget integration. It uses the installed CLI to show agent, thermal, battery and network status; left click opens the dashboard, right click toggles Auto/Off. The host's WidgetButton supplies theme and vertical-bar geometry.

After this integration is merged and tested, install from the repository root:

```sh
omarchy plugin add https://github.com/Mina-Sayed/sahran.git --enable
```

Install and start the Sahran user service separately. This plugin does not run an install hook or request sudo.

## Local development

```sh
omarchy plugin validate .
qmllint -I "$OMARCHY_PATH/shell" packaging/omarchy/BarWidget.qml
```

For testing an unmerged branch, copy the manifest and QML from this directory to a new plugin directory under ~/.config/omarchy/plugins/. Validate and enable the plugin, then check the bar on actual Omarchy. Check vertical and horizontal layouts, offline state, clicks, reload and removal. Remove with `omarchy plugin remove io.github.mina-sayed.sahran`. The daemon remains independent.

Status: experimental until verified on the actual shell.
