# minecraft-legacy-skin-proxy

Brings skins and capes back to **Minecraft 1.7.5 and older**: Beta, 1.0, 1.2.5, 1.4.7, 1.5.2, 1.6.4, 1.7.2 and everything in between.

No mods, no Forge or Fabric, and it works with any launcher: the vanilla launcher, Prism, MultiMC, TLauncher, or anything else. Install it once and it keeps working: it starts with Windows on its own.

## Why skins are missing

Old versions download skins by player name:

| Versions      | Skin URL                                                  |
| ------------- | --------------------------------------------------------- |
| 1.3 to 1.7.5  | `http://skins.minecraft.net/MinecraftSkins/<name>.png`    |
| Beta to 1.2.5 | `http://s3.amazonaws.com/MinecraftSkins/<name>.png`       |

Mojang shut both down, so every player shows up as Steve. Newer versions (1.7.6+) use a different system, so they still work.

## How it works

1. One line in the Windows hosts file points `skins.minecraft.net` to your own PC (`127.0.0.1`). With the Beta to 1.2.5 option, a second line does the same for `s3.amazonaws.com`.
2. A small background service answers those requests. It looks the player up in Mojang's current API, downloads the skin and cape, and converts them to the old format:
   - 64x64 skins become 64x32. The second layer (jacket, sleeves, pants) is drawn onto the first, because old versions have only one layer.
   - Slim (Alex-style) arms are widened from 3 to 4 pixels, so they don't look broken.
   - Capes are served as 64x32.
3. Results are cached for 15 minutes, so the Mojang API is called once per player.

Nothing else on your PC is touched, and other sites are not affected.

### About the Beta to 1.2.5 option

`s3.amazonaws.com` is Amazon S3, which many other programs and websites use. So with this option, every request to it that is not a Minecraft skin or cape is passed on to the real S3:

- Plain HTTP goes through a reverse proxy to Amazon.
- HTTPS is passed through as raw, still-encrypted TCP. The proxy never decrypts it, and the certificate is Amazon's own, so nothing changes for the program on the other end.
- The real address of `s3.amazonaws.com` is looked up with DNS over HTTPS (1.1.1.1, with 8.8.8.8 as a fallback), since the system resolver would answer `127.0.0.1` from the hosts file.

If you only play 1.3 or newer, choose the plain install and leave S3 alone.

## Install (Windows)

1. Download `legacy-skin-proxy.exe` from [Releases](../../releases).
2. Double-click it and allow administrator rights when Windows asks (they are needed to edit the hosts file and register the service).
3. Choose **1) Install for 1.3 to 1.7.5**, or **2) Install for Beta to 1.7.5** if you also play 1.2.5 or older.
4. Restart Minecraft if it was open.

The service starts with Windows, so you can forget about it. To check it, run the exe and choose **4) Test a skin**. Installing again with the other option switches between the two.

**Uninstall:** run the exe and choose **3) Uninstall**. It removes the service, the hosts lines and the files.

Command line, if you prefer:

```
legacy-skin-proxy install          # 1.3 to 1.7.5
legacy-skin-proxy install --s3     # Beta to 1.7.5
legacy-skin-proxy uninstall
legacy-skin-proxy status
legacy-skin-proxy test Notch
legacy-skin-proxy run [-s3]        # foreground, no service
```

### Possible problems

- **Port 80 is in use.** The proxy listens on `127.0.0.1:80` (and `127.0.0.1:443` with the Beta to 1.2.5 option). If IIS, XAMPP or another web server uses one of them, the installer tells you. Stop that program, then install again.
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
