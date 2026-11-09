"""Safe helpers for isolated offline recovery drills."""
from pathlib import Path
import os,tarfile

def extract_state(archive:Path,target:Path,*,existing_empty:bool=False)->None:
 if target.is_symlink(): raise ValueError('restore target is a symlink')
 if target.exists() and not (existing_empty and target.is_dir() and not any(target.iterdir())):
  raise ValueError('restore target exists or is not empty')
 target=target.resolve()
 with tarfile.open(archive) as tar:
  members=tar.getmembers()
  for member in members:
   dest=(target/member.name).resolve()
   if not dest.is_relative_to(target) or not (member.isfile() or member.isdir() or member.issym() or member.islnk()):
    raise ValueError('unsafe archive member')
   if member.issym() or member.islnk():
    origin=dest.parent if member.issym() else target
    if Path(member.linkname).is_absolute() or not (origin/member.linkname).resolve().is_relative_to(target):
     raise ValueError('unsafe archive link')
  target.mkdir(parents=True,mode=0o700,exist_ok=existing_empty)
  def preserve_owner(member,destination):
   safe=tarfile.data_filter(member,destination)
   return safe.replace(uid=member.uid,gid=member.gid,mode=member.mode)
  tar.extractall(target,filter=preserve_owner)

def reset_loki_checkpoints(root:Path)->None:
 for path in root.glob('**/*.loki-offset'): path.unlink()
