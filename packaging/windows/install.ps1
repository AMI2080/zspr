# Downloads zspr, checks its SHA-256 checksum, and installs it for your Windows
# account. It does not need administrator rights.
#
#   irm https://raw.githubusercontent.com/AMI2080/zspr/main/packaging/windows/install.ps1 | iex
#
# It uses .NET for the checksum and the ZIP file. In Windows PowerShell,
# Get-FileHash and Expand-Archive are scripts, which Windows blocks by default.
param(
    [string]$Version, # Such as v0.1.0. The default is the latest release.
    [switch]$NoPath,  # Do not change PATH.
    [string]$ReleasesUrl = 'https://github.com/AMI2080/zspr/releases' # Replaced in tests.
)

function Get-ZsprFile([string]$Url, [string]$Path) {
    try {
        Invoke-WebRequest -Uri $Url -OutFile $Path -UseBasicParsing
    } catch {
        throw "Could not download ${Url}: $($_.Exception.Message)"
    }
}

function Get-ZsprHash([string]$Path) {
    $sha256 = [Security.Cryptography.SHA256]::Create()
    $stream = [IO.File]::OpenRead($Path)
    try {
        return [BitConverter]::ToString($sha256.ComputeHash($stream)).Replace('-', '')
    } finally {
        $stream.Dispose()
        $sha256.Dispose()
    }
}

# Copies zspr.exe out of the ZIP file. It replaces an older version in one step,
# so a failure keeps the older one.
function Install-ZsprProgram([string]$Zip, [string]$Destination) {
    Add-Type -AssemblyName System.IO.Compression, System.IO.Compression.FileSystem
    $new = "$Destination.new"
    $archive = [IO.Compression.ZipFile]::OpenRead($Zip)
    try {
        $entry = $archive.GetEntry('zspr.exe')
        if (-not $entry) { throw 'The downloaded file does not contain zspr.exe.' }
        [IO.Compression.ZipFileExtensions]::ExtractToFile($entry, $new, $true)
    } finally {
        $archive.Dispose()
    }
    try {
        if (Test-Path -LiteralPath $Destination) {
            [IO.File]::Replace($new, $Destination, [NullString]::Value)
        } else {
            [IO.File]::Move($new, $Destination)
        }
    } catch {
        Remove-Item -LiteralPath $new -Force -ErrorAction SilentlyContinue
        throw "Could not replace ${Destination}. Stop any zspr command that is still running, then try again. ($($_.Exception.Message))"
    }
}

# Adds the folder to the end of the user's PATH. It keeps the type of the value
# and entries such as %JAVA_HOME% as they are.
function Add-ZsprToPath([string]$Folder) {
    $key = [Microsoft.Win32.Registry]::CurrentUser.CreateSubKey('Environment')
    try {
        $path = [string]$key.GetValue('Path', '', 'DoNotExpandEnvironmentNames')
        $kind = [Microsoft.Win32.RegistryValueKind]::ExpandString
        if ($key.GetValueNames() -contains 'Path') { $kind = $key.GetValueKind('Path') }
        $entries = $path -split ';' | ForEach-Object {
            [Environment]::ExpandEnvironmentVariables($_).Trim().Trim('"').TrimEnd('\')
        }
        if ($entries -contains $Folder) { return }
        if ($path -and -not $path.EndsWith(';')) { $path += ';' }
        $key.SetValue('Path', $path + $Folder, $kind)
    } finally {
        $key.Dispose()
    }
    # Removing a variable, even a missing one, tells Windows to read PATH again.
    [Environment]::SetEnvironmentVariable('ZSPR_INSTALL_REFRESH', $null, 'User')
}

# A function, so that an incomplete download of this script does nothing.
function Install-Zspr([string]$Version, [bool]$ChangePath, [string]$ReleasesUrl) {
    $ErrorActionPreference = 'Stop'
    $ProgressPreference = 'SilentlyContinue' # It makes downloads very slow.
    [Net.ServicePointManager]::SecurityProtocol = [Net.ServicePointManager]::SecurityProtocol -bor [Net.SecurityProtocolType]::Tls12

    if ($Version -and $Version -notmatch '^v\d[0-9A-Za-z.-]*$') {
        throw "Invalid version '$Version'. Use a release name such as v0.1.0."
    }
    # A 32-bit PowerShell reports the real processor in the first variable.
    $processor = $env:PROCESSOR_ARCHITEW6432
    if (-not $processor) { $processor = $env:PROCESSOR_ARCHITECTURE }
    switch ($processor) {
        'AMD64' { $arch = 'amd64' }
        'ARM64' { $arch = 'arm64' }
        default { throw "zspr does not support this processor: $processor" }
    }

    $temp = Join-Path ([IO.Path]::GetTempPath()) ('zspr-' + [Guid]::NewGuid())
    New-Item -ItemType Directory -Path $temp | Out-Null
    try {
        $from = "$ReleasesUrl/latest/download"
        if ($Version) { $from = "$ReleasesUrl/download/$Version" }
        $checksums = Join-Path $temp 'checksums.txt'
        Get-ZsprFile "$from/checksums.txt" $checksums

        # The list also gives the version of the latest release.
        $pattern = "^([0-9a-f]{64})  (zspr_(v\d[0-9A-Za-z.-]*)_windows_$arch\.zip)$"
        $found = @([IO.File]::ReadAllLines($checksums) | Where-Object { $_ -match $pattern })
        if ($found.Count -ne 1) { throw "The release has no single checksum for windows_$arch. Nothing was installed." }
        $null = $found[0] -match $pattern
        $expected, $file, $release = $Matches[1], $Matches[2], $Matches[3]
        if ($Version -and $release -ne $Version) { throw "The checksums are for $release, not $Version. Nothing was installed." }

        Write-Host "Downloading zspr $release for windows_$arch..."
        $zip = Join-Path $temp 'zspr.zip'
        Get-ZsprFile "$ReleasesUrl/download/$release/$file" $zip
        if ((Get-ZsprHash $zip) -ne $expected) {
            throw 'The checksum of the download is wrong. The file is damaged or was changed. Nothing was installed.'
        }
        Write-Host 'The checksum is correct.'

        # The double-click installer uses this folder too.
        $folder = Join-Path $env:LOCALAPPDATA 'Programs\zspr'
        New-Item -ItemType Directory -Path $folder -Force | Out-Null
        $program = Join-Path $folder 'zspr.exe'
        Install-ZsprProgram $zip $program
    } finally {
        Remove-Item -LiteralPath $temp -Recurse -Force -ErrorAction SilentlyContinue
    }

    Write-Host "Installed zspr $release in $folder"
    if (-not $ChangePath) { return }

    Add-ZsprToPath $folder
    if (($env:Path -split ';') -notcontains $folder) { $env:Path = $env:Path.TrimEnd(';') + ";$folder" }
    $first = Get-Command zspr -CommandType Application -ErrorAction SilentlyContinue | Select-Object -First 1
    if ($first -and $first.Source -ne $program) {
        Write-Warning "Your terminal will run another copy of zspr first. Delete it to use this one: $($first.Source)"
    }
    Write-Host "`nTo sign in, run:`n`n  zspr auth login`n"
}

Install-Zspr -Version $Version -ChangePath (-not $NoPath) -ReleasesUrl $ReleasesUrl
