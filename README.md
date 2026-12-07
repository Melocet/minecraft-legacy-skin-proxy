# minecraft-legacy-skin-proxy

Brings skins and capes back to **Minecraft 1.7.5 and older** (1.2.5, 1.4.7, 1.5.2, 1.6.4, 1.7.2 ...).

No mods, no Forge or Fabric, and it works with any launcher: the vanilla launcher, Prism, MultiMC, TLauncher, or anything else. Install it once and it keeps working: it starts with Windows on its own.

## Why skins are missing

Old versions download skins from `http://skins.minecraft.net/MinecraftSkins/<name>.png`. Mojang shut that host down, so every player shows up as Steve. Newer versions (1.7.6+) use a different system, so they still work.

## How it works

1. One line in the Windows hosts file points `skins.minecraft.net` to your own PC (`127.0.0.1`).
2. A small background service answers those requests. It looks the player up in Mojang's current API, downloads the skin and cape, and converts them to the old format:
   - 64x64 skins become 64x32. The second layer (jacket, sleeves, pants) is drawn onto the first, because old versions have only one layer.
   - Slim (Alex-style) arms are widened from 3 to 4 pixels, so they don't look broken.
   - Capes are served as 64x32.
3. Results are cached for 15 minutes, so the Mojang API is called once per player.

Nothing else on your PC is touched, and other sites are not affected.

## Install (Windows)

1. Download `legacy-skin-proxy.exe` from [Releases](../../releases).
2. Double-click it and allow administrator rights when Windows asks (they are needed to edit the hosts file and register the service). Then choose **1) Install**.
3. Restart Minecraft if it was open.

The service starts with Windows, so you can forget about it. To check it, run the exe and choose **3) Test**.

**Uninstall:** run the exe and choose **2) Uninstall**. It removes the service, the hosts line and the files.

Command line, if you prefer:

```
legacy-skin-proxy install
legacy-skin-proxy uninstall
legacy-skin-proxy status
legacy-skin-proxy test Notch
legacy-skin-proxy run          # foreground, no service
```

### Possible problems

- **Port 80 is in use.** The proxy listens on `127.0.0.1:80`. If IIS, XAMPP or another web server uses port 80, the installer tells you. Stop that program, then install again.
- **Antivirus blocks the hosts file.** Some antivirus tools block changes to the hosts file. Allow it, or add this line yourself and run `install` again:
  `127.0.0.1 skins.minecraft.net # legacy-skin-proxy`
- **Cracked/offline names.** A skin shows only if the name belongs to a premium Minecraft account. Other names get the default skin, as before.
- **Only your PC is affected.** The proxy changes what your own game shows. Other players need to install it on their own PCs to see skins.

## Linux / macOS

The proxy itself works there too; only the installer is Windows-only.

```
echo "127.0.0.1 skins.minecraft.net" | sudo tee -a /etc/hosts
sudo ./legacy-skin-proxy run
```

## Build

```
go build -trimpath -ldflags "-s -w" -o legacy-skin-proxy.exe .
go test ./...
```

## License

MIT
