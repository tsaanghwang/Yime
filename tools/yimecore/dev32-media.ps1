# Build a data-only optical image. No volume mounts or guest operations.
[CmdletBinding()]
param([Parameter(Mandatory)][string]$Directory, [Parameter(Mandatory)][string]$Destination)
$ErrorActionPreference = 'Stop'
$entries = @(Get-ChildItem -LiteralPath $Directory -Force)
if ($entries.Count -ne 1 -or $entries[0].Name -cne 'TEST32.TAR' -or
    $entries[0].PSIsContainer -or $entries[0].LinkType) { throw 'Expected only TEST32.TAR' }
Add-Type -TypeDefinition @'
using System;
using System.IO;
using System.Runtime.InteropServices;
using System.Runtime.InteropServices.ComTypes;

public static class Dev32Stream {
    public static void Write(object source, string output, long remaining) {
        var stream = (IStream)source;
        var buf = new byte[1024*1024];
        IntPtr read = Marshal.AllocCoTaskMem(sizeof(int));
        try {
            using(var file = new FileStream(output, FileMode.CreateNew, FileAccess.Write)) {
                while (remaining > 0) {
                    int size = (int)Math.Min(remaining, buf.Length);
                    stream.Read(buf, size, read);
                    int count = Marshal.ReadInt32(read);
                    if (count <= 0 || count > size) throw new EndOfStreamException();
                    file.Write(buf, 0, count);
                    remaining -= count;
                }
            }
        } finally { Marshal.FreeCoTaskMem(read); }
    }
}
'@
$image = New-Object -ComObject IMAPI2FS.MsftFileSystemImage
$image.FileSystemsToCreate = 3
$image.VolumeName = 'YIME32'
$image.Root.AddTree($Directory, $false)
$result = $image.CreateResultImage()
[Dev32Stream]::Write($result.ImageStream, $Destination, [long]$result.TotalBlocks * $result.BlockSize)
