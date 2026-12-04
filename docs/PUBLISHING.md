# Publishing checklist (maintainers)

1. Merge only after CI, race tests and platform smoke tests pass.
2. Tag the reviewed release and verify the GitHub Actions release artifacts.
3. Verify the package name is available on AUR and configure your AUR account with an SSH public key.
4. On Arch Linux, install base-devel, git, pacman-contrib and namcap.
5. From the repository root, prepare the AUR package against an existing release tag:

   ```sh
   bash packaging/aur/prepare-aur.sh 0.3.0 /path/to/aur-worktree
   ```

   The script regenerates source checksums and .SRCINFO, builds/tests the package, and runs namcap. Review the output and both files before publishing.
6. Install the built package in a clean Arch VM, enable the user service, inspect status and test uninstall. Do not test lid or thermal behavior on a laptop in a bag.
7. Publish manually from your authenticated AUR worktree only after verification:

   ```sh
   git add PKGBUILD .SRCINFO
   git commit -m "Update sahran package"
   git push
   ```

Never publish a package with SKIP source checksums. AUR is community maintained, not an official Arch repository. The root manifest supports direct Omarchy git installation after runtime validation; any curated marketplace listing is a separate distribution path.
