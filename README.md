# haven

NixOS for the ASUS PN51-E1 under the projector. It is a media center for the couch and a remote work box over SSH.

## Layout

- **Nix defines the OS**: `configuration.nix` (+ machine-generated `hardware-configuration.nix`) describes the system and installs all packages.
- **raj's dotfiles**: `zsh/`, `git/` and `nvim/`. The repo is cloned as raj's `~/.config`, so they land in place without symlinking.
- **TV dotfiles**: `tv/niri/`, `tv/foot/` and `tv/wob/`. Nix installs them into `/etc`, because raj's home is still locked when the TV logs in.
- **Smart home**: `lights/`, a Go service that controls the Matter bulbs. See [Smart home](#smart-home).

## Users and encryption

- **tv** logs in at boot and runs the TV desktop. It has no password, no sudo and no SSH access.
- **raj** is the admin and the only SSH user. Its home is the `raj` volume.

The disk has three partitions:

| Partition | Encryption | Unlocks |
| --- | --- | --- |
| `ESP` | None | - |
| `tv` | LUKS | At boot by the TPM, while Secure Boot is unchanged (PCR 7). The passphrase is the fallback. |
| `raj` | LUKS | Only by its passphrase, at raj's first login after boot. zsh asks for the sudo password, then the passphrase. |

While the `raj` volume is locked, `/home/raj` is an empty read-only directory. SSH keys still work, because NixOS keeps them in `/etc/ssh/authorized_keys.d`.

## TV desktop

niri with one fullscreen app per workspace:

| Key | Workspace |
| --- | --- |
| Mod+1 | YouTube TV interface |
| Mod+2 | Steam Big Picture |
| Mod+3 | Terminal and browser, side by side |

Mod+T opens a terminal, Mod+B a browser, and Mod+Shift+/ lists every key.

To upscale a game, set its Steam launch options to `gamescope -w 1280 -h 720 -f -F fsr -- %command%`.

## Install

A minimal-ISO install of this flake straight onto encrypted partitions, then Secure Boot and TPM unlocking.

1. In the BIOS (F2 or Del at power on):

    - **Advanced → Trusted Computing:** keep Security Device Support enabled and Pending Operation at None.
    - **Advanced → Restore AC Power Loss:** set both AC power loss items to Power On, so haven boots by itself after a power cut.
    - **Advanced → HDMI CEC Control:** leave it disabled, so switching the projector off can't shut haven down.
    - **Boot → Secure Boot:** set Factory Key Provision to Disabled first, or the firmware reinstalls its keys on the next boot. Then choose Reset To Setup Mode. In setup mode the firmware boots unsigned images, so the installer still starts.

    Press F10 to save.

2. Download the **Minimal ISO** from [NixOS](https://nixos.org/download/#nixos-iso), then write it to a USB stick:

    ```sh
    lsblk # To find the correct disk
    sudo dd if=nixos-minimal-*.iso of=/dev/sdX bs=4M status=progress oflag=sync
    ```

3. Boot the stick and choose the installer with the latest kernel, not LTS. haven runs the latest kernel, so Wi-Fi in the installer behaves as it will after install. Then switch to superuser and check that the output shows `Secure Boot: disabled (setup)` and `TPM2 Support: yes`:

    ```sh
    sudo -i
    bootctl
    ```

4. Connect to Wi-Fi:

    ```sh
    nmcli device wifi connect "YOUR-NETWORK" --ask
    ```

5. Find the disk with `lsblk`, then partition it. The config finds the partitions by these names. Size `tv` for the Nix store and Steam games:

    ```sh
    parted -s /dev/nvme0n1 -- mklabel gpt mkpart ESP fat32 1MiB 1GiB set 1 esp on mkpart tv 1GiB 256GiB mkpart raj 256GiB 100%
    ```

6. Encrypt, format and mount the partitions. Use a different passphrase for each volume. The `tv` passphrase is the recovery passphrase for when the TPM refuses:

    ```sh
    cd /dev/disk/by-partlabel
    cryptsetup luksFormat tv
    cryptsetup luksFormat raj
    cryptsetup open tv tv
    cryptsetup open raj raj
    mkfs.ext4 -L tv /dev/mapper/tv
    mkfs.ext4 -L raj /dev/mapper/raj
    mkfs.fat -F32 -n boot ESP
    cryptsetup close raj
    mount /dev/mapper/tv /mnt
    mount -m ESP /mnt/boot
    ```

7. Clone this repo, generate the hardware config into it and create the Secure Boot keys. Flakes only see files git tracks, so the hardware config needs adding:

    ```sh
    git clone https://github.com/siliconwitch/dotfiles-haven /mnt/root/haven
    cd /mnt/root/haven
    nixos-generate-config --root /mnt --dir .
    git add -N hardware-configuration.nix
    nix-shell -p sbctl --run "sbctl create-keys"
    cp -a --parents /var/lib/sbctl /mnt
    ```

8. Install, then set raj's password before rebooting, because SSH accepts passwords. root gets no password; raj uses sudo:

    ```sh
    nixos-install --flake .#haven --no-root-passwd
    nixos-enter -c 'passwd raj'
    reboot
    ```

9. Type the `tv` passphrase at boot. The TV desktop starts on the first console. Press Ctrl+Alt+F2 for a text console, log in as raj and connect to Wi-Fi:

    ```sh
    iwctl station wlan0 connect "YOUR-NETWORK"
    ```

10. Check every boot file is signed, then enroll the keys. The `kernel-` files are expected to be unsigned. Enrolling takes the firmware out of setup mode, so from the next boot it only runs images signed with these keys:

    ```sh
    sudo sbctl verify
    sudo sbctl enroll-keys --microsoft
    sudo reboot
    ```

11. Type the `tv` passphrase again and log in as raj on Ctrl+Alt+F2. Confirm Secure Boot is on, then enroll the TPM. Do this after Secure Boot is on, because turning it on changes PCR 7:

    ```sh
    bootctl # Secure Boot: enabled (user)
    sudo systemd-cryptenroll --tpm2-device=auto --tpm2-pcrs=7 /dev/disk/by-partlabel/tv
    ```

12. Move the config into place as raj's dotfiles. The login in step 11 unlocked the `raj` volume:

    ```sh
    sudo chown raj:users /home/raj
    sudo chmod 700 /home/raj

    sudo mv /root/haven /home/raj/.config
    sudo chown -R raj:users /home/raj/.config
    ```

13. Reboot. It should go straight to YouTube without asking for a passphrase. Sign in to YouTube and Steam on the TV.

14. From the laptop, SSH in as raj, which unlocks the `raj` volume, and connect Tailscale:

    ```sh
    ssh -p 3439 raj@<haven's LAN address>
    sudo tailscale up
    ```

15. Create an SSH key for GitHub access, then commit the hardware config:

    ```sh
    ssh-keygen -t ed25519 -C "raj@haven"
    cat ~/.ssh/id_ed25519.pub # add at GitHub → Settings → SSH and GPG keys

    git -C ~/.config remote set-url origin git@github.com:siliconwitch/dotfiles-haven.git
    git -C ~/.config add hardware-configuration.nix
    git -C ~/.config commit -m "Add haven hardware config"
    git -C ~/.config push
    ```

16. Log in to Claude Code and GitHub:

    ```sh
    claude
    gh auth login
    ```

## Daily use

The `raj` volume is locked after every boot. raj's first login unlocks it and restarts zsh in the unlocked home. Commands run over SSH without a shell, such as `ssh haven ls`, skip the unlock.

To lock it again, close every shell using it, then:

```sh
sudo umount /home/raj
sudo systemctl stop systemd-cryptsetup@raj.service
```

## Storage Box backup

`storagebox-backup.service` copies the `vault` folder of the Hetzner Storage Box into `~/storagebox` at 04:00 each night:

- `current/` matches `vault` as of the last run.
- `deleted/<date>-<time>/` holds the files that run deleted or overwrote. Each folder is removed after 30 days.

The box holds rclone crypt ciphertext, so the backup does too, and haven never needs the vault key. The run is skipped while the `raj` volume is locked, so after a reboot the next backup is the first night after raj logs in. The box's `/.zfs` snapshot directory and the sub-account's `.ssh` key directory are excluded.

rclone only deletes after it lists the whole folder without errors, so a bad key or a lost connection fails the run and deletes nothing. Each successful run updates `~/storagebox/last-success`. raj's prompt shows `haven (storage box error)` when no run has succeeded in 48 hours.

To set it up:

1. In the Hetzner Console, create a sub-account for haven with `SSH Support` and `External Reachability` on, and `vault` as its base directory.

2. On haven, create a key for it:

    ```sh
    ssh-keygen -t ed25519 -N "" -f ~/.ssh/storagebox
    ```

3. Upload the key to the sub-account. `<sub-account>` is the username the Console shows, such as `u123456-sub1`. This asks for the sub-account's password and writes the key to `vault/.ssh/authorized_keys` on the box:

    ```sh
    ssh-copy-id -i ~/.ssh/storagebox.pub -p 23 -s <sub-account>@<sub-account>.your-storagebox.de
    ```

4. In the Console, turn `Read-only` on for the sub-account.

5. Add the host to `~/.ssh/config`:

    ```
    Host storagebox
      HostName <sub-account>.your-storagebox.de
      Port 23
      User <sub-account>
      IdentityFile ~/.ssh/storagebox
    ```

6. Connect once to accept the host key and check the login:

    ```sh
    ssh storagebox ls
    ```

7. Check that the sub-account is read-only. This should fail:

    ```sh
    ssh storagebox mkdir readonly-test
    ```

8. Start the first run, which downloads all of `vault`, and follow it:

    ```sh
    sudo systemctl start --no-block storagebox-backup
    journalctl -fu storagebox-backup
    ```

## Smart home

`lights` controls the Matter bulbs in the living room and hallway from the BILRESA scroll wheels and from scene requests. It sends commands through matterjs-server, which holds the Matter fabric, and the nRF52840 Thread radio. The `lights.json` block in `configuration.nix` declares the remotes, the bulbs by Matter node ID, their brightness and the colour temperature.

Every remote and every channel on it does the same:

- **Single click:** when any bulb is off, turns every bulb on at the dial's start brightness. Otherwise turns every bulb off.
- **Double click:** cinema mode. Every bulb goes to its `cinema` brightness, or off.
- **Wheel:** brightens or dims every bulb by the dial's step, outside cinema mode and while the bulbs are on.

To set the same states from elsewhere, for example from a Siri Shortcut's "Get Contents of URL" action with method POST, use the scene `on`, `off` or `cinema`:

```sh
curl -X POST http://haven.local:8080/scene/on
```

`POST /toggle` acts like a single click, and `POST /dial/up` and `POST /dial/down` like one click of the wheel. On the TV desktop, Mod+Left toggles the lights, Mod+Up and Mod+Down change their brightness, and Mod+Right sets cinema mode.

To add a device:

1. Put the device in pairing mode, then pair it over Bluetooth with the code on its label. `<code>` is the 11-digit code or the `MT:` text of the QR code. The command prints the device's node ID:

    ```sh
    lights pair <code>
    ```

2. For a remote, print its events while pressing and turning it, to check that haven receives them:

    ```sh
    lights watch
    ```

3. Add the node ID to the `lights.json` block in `configuration.nix` and rebuild.

To remove a device, delete it from `configuration.nix`, rebuild, then:

```sh
lights remove <node>
```

The Matter fabric keys live in `/var/lib/private/matterjs-server` and the Thread network key in `/var/lib/thread`, and nothing backs them up. To move to a new machine, copy both directories across before matterjs-server and otbr-agent first start. Without them, every bulb and remote needs a factory reset and pairing again. The Thread radio holds no network state, so a new one works with the copied directories.

## Rebuilds

After setup, rebuild from raj's shell:

```sh
sudo nixos-rebuild switch --flake ~/.config#haven
```

## Documentation

- NixOS manual: https://nixos.org/manual/nixos/stable/
- Options: https://search.nixos.org/options
- Lanzaboote: https://github.com/nix-community/lanzaboote
- Niri: https://niri-wm.github.io/niri/
- Neovim: https://neovim.io/doc/user/
