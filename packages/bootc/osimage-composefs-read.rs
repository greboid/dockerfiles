// Read one file from the same verified deployment tree bootc uses at boot.
use anyhow::{Context, Result, ensure};
use cap_std_ext::cap_std::fs::Dir;
use std::{env, fs::File, io, os::fd::OwnedFd};

fn main() -> Result<()> {
    let args: Vec<_> = env::args_os().skip(1).collect();
    ensure!(
        args.len() == 2,
        "usage: osimage-composefs-read DIGEST RELATIVE-PATH"
    );
    let digest = args[0].to_str().context("invalid digest")?;
    let sysroot: OwnedFd = File::open("/sysroot")?.into();
    let mount = bootc_initramfs_setup::mount_composefs_image(&sysroot, digest, false)?;
    let root = Dir::from_std_file(File::from(mount));
    let mut file = root.open(&args[1])?;
    ensure!(file.metadata()?.is_file(), "expected a regular file");
    io::copy(&mut file, &mut io::stdout().lock())?;
    Ok(())
}
