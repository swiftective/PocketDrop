# PocketDrop

PocketDrop is a small, independent Windows x64 file transfer app for a phone running KDE Connect. The Windows executable works by itself. There is no installer, login, cloud relay, startup task or always-running service.

**[Download PocketDrop.exe for Windows x64](https://github.com/swiftective/PocketDrop/releases/latest/download/PocketDrop.exe)** · [Release notes](https://github.com/swiftective/PocketDrop/releases/latest)

## First connection

1. Put the phone and PC on the same trusted local Wi-Fi. Open PocketDrop.exe. Windows may ask about this unsigned application. Allow network access only on a network you trust. PocketDrop does not change firewall rules or network profiles.
2. Open KDE Connect on the phone and refresh its device list. Select the PC name shown near the top of PocketDrop and request pairing.
3. Compare the eight characters on both screens. Click **Codes match · Pair** only for a request you initiated with a matching code. Requests expire after 28 seconds.

## Move files

- **PC to phone** — click **Send files…** and select one or more files, or drag files from Explorer onto PocketDrop. Folders need to be zipped first. The phone controls its destination.
- **Phone to PC** — choose the paired PC in KDE Connect and use **Send files**. You can also share a file to KDE Connect from another app. Once paired, the PC automatically accepts files from that phone while PocketDrop is open. Use **Open inbox** for the PocketDrop folder inside Windows Downloads.
- Existing files are preserved. Repeated names get a number such as `Photo (1).jpg`. Transfers use 64 KiB chunks. The app never opens a received file for you. A Windows sender reports success after writing the encrypted stream. Check the phone to confirm it saved the file.
- Minimize to keep receiving. Closing PocketDrop stops the listener. Use **Forget phone** before pairing a different device. Remove the pairing on the phone too if it was offline.

## Troubleshooting

- If the PC is missing, open KDE Connect on the phone, click **Refresh** in PocketDrop and refresh on the phone. Alternatively enter the phone's local IPv4 address from its Wi-Fi details into **Phone IP** and click **Connect**. Then request pairing on the phone. Direct connection expects protocol 8 and TCP 1716 on the phone.
- On trusted home Wi-Fi, check that the network is classified correctly in Windows. If needed, allow PocketDrop for private networks in Windows Security. Keep the firewall on. Guest networks, VPNs and Wi-Fi client isolation can prevent devices from reaching each other. A direct IP can help with discovery. Sending still requires the phone to reach an inbound TCP connection on the PC.
- Keep the phone app open while testing. Check that its sharing feature, file permissions and any requested destination folder are enabled. Make sure clocks are correct on both devices. If the phone was reinstalled, forget its old pairing first.
- This app handles ordinary files of known size over private or link-local IPv4. It remembers one phone. It does not implement folders, clipboard, text or URL sharing, remote controls or file browsing.
- The Windows account protects the local identity and paired certificate fingerprint via DPAPI in `%LOCALAPPDATA%\PocketDrop\device.dat`. Keep this file private. Received files are stored separately. To remove the application, close it and delete the executable. To reset its identity, remove the pairing from both sides and remove device.dat while the app is closed.

## Building

Use Go on 64-bit Windows. The supplied build used Go 1.27.5, the standard library and Windows APIs. No Go installation is needed to run the compiled app.

```powershell
go test -trimpath ./...
go vet ./...
go build -trimpath -ldflags "-s -w -H=windowsgui" -o PocketDrop.exe .
```

The included .syso is a Windows resource object with the multiresolution icon, phone artwork, version and manifest. The dark glass interface uses native controls, Windows fonts and GDI. PocketDrop requests Desktop Acrylic on supported Windows 11 systems when transparency effects are enabled. With transparency off, the glass panels show the app's own shaded background. No desktop capture or settings changes are needed. The app caches one background at the window's DPI. The icon and phone illustration are generated at build time by resources/icon.go. No animation loop or external UI framework is used. To regenerate it, use `resources\regenerate.ps1` with Zig's resource compiler and the .NET Framework CVTRES tool. The standard build does not require those tools.

The application uses UDP 1716 for discovery and chooses TCP ports in 1716–1764 for control and transfer connections. It advertises the PC name and a random device ID at startup and on refresh. It verifies the paired certificate for each TLS file connection and does not accept incoming files from unpaired peers. The file chooser runs in a temporary instance of PocketDrop to release Windows shell resources when the dialog closes.

## References

- [Windows system backdrop materials](https://learn.microsoft.com/en-us/windows/win32/api/dwmapi/ne-dwmapi-dwm_systembackdrop_type)

- [KDE Connect pairing and sharing guide](https://userbase.kde.org/KDEConnect)
- [KDE Connect protocol reference](https://github.com/KDE/kdeconnect-meta/blob/work/protocol-schemas/protocol.md)
- [KDE Connect Android implementation](https://github.com/KDE/kdeconnect-android/tree/master/src/main/java/org/kde/kdeconnect)
- [Microsoft guidance on Windows Firewall](https://support.microsoft.com/en-us/windows/security/firewall/risks-of-allowing-apps-through-windows-firewall)

## License

[MIT License](LICENSE) © 2026 swiftective
