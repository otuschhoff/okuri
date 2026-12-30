#Requires -RunAsAdministrator
param(
    [string]$BinaryPath = "C:\Program Files\okuri\okuri.exe",
    [string]$ConfigPath = "C:\ProgramData\okuri\config.yaml",
    [string]$ServiceName = "okuri"
)

$ErrorActionPreference = "Stop"

if (-not (Test-Path $BinaryPath)) {
    throw "okuri binary not found at $BinaryPath"
}
if (-not (Test-Path $ConfigPath)) {
    throw "okuri config not found at $ConfigPath"
}

$binArg = "`"$BinaryPath`" serve --config `"$ConfigPath`""

if (Get-Service -Name $ServiceName -ErrorAction SilentlyContinue) {
    Stop-Service -Name $ServiceName -Force -ErrorAction SilentlyContinue
    sc.exe delete $ServiceName | Out-Null
    Start-Sleep -Seconds 2
}

New-Service `
    -Name $ServiceName `
    -BinaryPathName $binArg `
    -DisplayName "okuri Dispatch & Shipping Service" `
    -Description "Single-binary dispatch, packing, carrier-bridge, and shipping-document service." `
    -StartupType Automatic | Out-Null

sc.exe failure $ServiceName reset= 86400 actions= restart/5000/restart/15000/restart/30000 | Out-Null
Start-Service -Name $ServiceName
Get-Service -Name $ServiceName
