# Runs a real update on Windows, as a person would: starts the installed (or unzipped) mormiView with its weekly reminder due, clicks the
# system's message boxes, and watches every window that appears until the new version is in place and running again.
# Fails when a console window shows, when a web page is offered or opened, or when the new version does not come up.
#   -Exe the old copy, -NewExe the program that has to be in its place afterwards, -Dest where it has to be (when not at -Exe),
#   -ExtraWindows how many other windows are open meanwhile (they have to stay), -Menu chooses Help > Check for updates instead of the reminder
param([string]$Dest = '', [string]$Exe, [string]$Expect, [int]$Seconds = 150, [int]$ExtraWindows = 0, [string]$NewExe = '', [switch]$Menu)
$ErrorActionPreference = 'Stop'
if (-not $Dest) { $Dest = $Exe }
Add-Type @'
using System; using System.Collections.Generic; using System.Runtime.InteropServices; using System.Text;
public class W {
  delegate bool P(IntPtr h, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumWindows(P p, IntPtr l);
  [DllImport("user32.dll")] static extern bool EnumChildWindows(IntPtr h, P p, IntPtr l);
  [DllImport("user32.dll")] static extern bool IsWindowVisible(IntPtr h);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetWindowTextW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetClassNameW(IntPtr h, StringBuilder s, int n);
  [DllImport("user32.dll")] static extern uint GetWindowThreadProcessId(IntPtr h, out uint pid);
  [DllImport("user32.dll")] public static extern bool PostMessageW(IntPtr h, uint m, IntPtr w, IntPtr l);
  [DllImport("user32.dll")] static extern IntPtr GetMenu(IntPtr h);
  [DllImport("user32.dll")] static extern IntPtr GetSubMenu(IntPtr m, int i);
  [DllImport("user32.dll")] static extern int GetMenuItemCount(IntPtr m);
  [DllImport("user32.dll")] static extern uint GetMenuItemID(IntPtr m, int i);
  [DllImport("user32.dll", CharSet=CharSet.Unicode)] static extern int GetMenuStringW(IntPtr m, uint i, StringBuilder s, int n, uint f);
  // chooses the menu item whose text holds the words
  public static bool Choose(IntPtr h, string words) { return Find(h, GetMenu(h), words.ToLower()); }
  static bool Find(IntPtr h, IntPtr m, string words) {
    for (int i = 0; m != IntPtr.Zero && i < GetMenuItemCount(m); i++) {
      IntPtr sub = GetSubMenu(m, i); if (sub != IntPtr.Zero) { if (Find(h, sub, words)) return true; continue; }
      var s = new StringBuilder(300); GetMenuStringW(m, (uint)i, s, 300, 0x400);
      if (s.ToString().Replace("&", "").ToLower().Contains(words)) { PostMessageW(h, 0x111, (IntPtr)GetMenuItemID(m, i), IntPtr.Zero); return true; }
    }
    return false; }
  static string T(IntPtr h) { var s = new StringBuilder(2000); GetWindowTextW(h, s, 2000); return s.ToString(); }
  static string C(IntPtr h) { var s = new StringBuilder(300); GetClassNameW(h, s, 300); return s.ToString(); }
  public class Win { public long H; public uint Pid; public string Class, Title, Text; }
  public static List<Win> All() {
    var r = new List<Win>();
    EnumWindows((h, l) => { if (IsWindowVisible(h)) { uint p; GetWindowThreadProcessId(h, out p); var w = new Win{H=(long)h, Pid=p, Class=C(h), Title=T(h), Text=""};
      if (w.Class == "#32770") EnumChildWindows(h, (c, m) => { var t = T(c); if (t != "") w.Text += "[" + t.Replace("\r"," ").Replace("\n"," ") + "]"; return true; }, IntPtr.Zero);
      r.Add(w); } return true; }, IntPtr.Zero);
    return r; }
}
'@
# the version is told by the file itself: the same bytes as the new release's program
$want = if ($NewExe) { (Get-FileHash $NewExe).Hash } else { '' }
function VersionOf($p) { try { if ((Get-FileHash $p -ErrorAction Stop).Hash -eq $want) { $Expect } else { 'not ' + $Expect } } catch { 'no file' } }
$conf = Join-Path $env:APPDATA 'mormiview'
New-Item -ItemType Directory -Force $conf | Out-Null
$(if ($Menu) { '{"remind":false}' } else { '{"remind":true,"asked":0}' }) | Set-Content (Join-Path $conf 'update.json') -Encoding ascii
$before = @{}; [W]::All() | ForEach-Object { $before[$_.H] = 1 }
$browsers = @(Get-Process msedge, chrome, firefox -ErrorAction SilentlyContinue | ForEach-Object Id)
Write-Host "start: $Exe $(VersionOf $Exe), expect $Expect"
$first = Start-Process $Exe -PassThru
$others = @(); for ($i = 0; $i -lt $ExtraWindows; $i++) { Start-Sleep 1; $others += Start-Process $Exe -PassThru }
$t0 = Get-Date; $seen = @{}; $bad = @(); $done = $false; $chosen = $false; $clicked = @{}
while (((Get-Date) - $t0).TotalSeconds -lt $Seconds) {
  foreach ($w in [W]::All()) {
    if ($before[$w.H]) { continue }
    $key = "$($w.H)|$($w.Title)|$($w.Text)"
    if (-not $seen[$key]) {
      $seen[$key] = 1; $pn = (Get-Process -Id $w.Pid -ErrorAction SilentlyContinue).ProcessName
      Write-Host ('{0,6:n1}s {1} ({2}) "{3}" {4}' -f ((Get-Date) - $t0).TotalSeconds, $pn, $w.Class, $w.Title, $w.Text)
      if ($w.Class -match 'ConsoleWindowClass|CASCADIA|PseudoConsole') { $bad += "console window: $pn '$($w.Title)'" }
      if ($w.Text -match ' page') { $bad += "offers a web page: $($w.Text)" }
    }
    if ($Menu -and -not $chosen -and $w.Class -eq 'wailsWindow' -and $w.Pid -eq $first.Id -and ((Get-Date) - $t0).TotalSeconds -gt 9) {
      $chosen = [W]::Choose([IntPtr]$w.H, 'check for updates'); Write-Host "menu item chosen: $chosen"
    }
    if ($w.Class -eq '#32770' -and -not $clicked[$w.H] -and $w.Text -match 'mormiView') {
      $clicked[$w.H] = 1; Start-Sleep -Milliseconds 300
      # Yes; a box with OK only takes IDOK
      if ($w.Text -match '&?Yes') { [void][W]::PostMessageW([IntPtr]$w.H, 0x111, [IntPtr]6, [IntPtr]0) } else { [void][W]::PostMessageW([IntPtr]$w.H, 0x111, [IntPtr]1, [IntPtr]0) }
    }
  }
  if ((VersionOf $Dest) -like "$Expect*") {
    $p = Get-Process mormiview -ErrorAction SilentlyContinue | Where-Object { $_.Id -ne $first.Id -and $others.Id -notcontains $_.Id -and $_.MainWindowHandle -ne 0 }
    if ($p -and -not $done) { $done = $true; Write-Host ('{0,6:n1}s the new version runs' -f ((Get-Date) - $t0).TotalSeconds); $Seconds = ((Get-Date) - $t0).TotalSeconds + 8 }
  }
  Start-Sleep -Milliseconds 60
}
if (-not $done) { $bad += "not updated: $Dest is $(VersionOf $Dest), running: $((Get-Process mormiview -ErrorAction SilentlyContinue | ForEach-Object Id) -join ',')" }
if (-not $first.HasExited) { $bad += 'the old window did not close' }
foreach ($o in $others) { if ($o.HasExited) { $bad += "another open window (pid $($o.Id)) was closed by the update" } }
if (@(Get-Process msedge, chrome, firefox -ErrorAction SilentlyContinue | Where-Object { $browsers -notcontains $_.Id }).Count) { $bad += 'a web browser was opened' }
Write-Host '--- processes left'; Get-CimInstance Win32_Process | Where-Object { $_.Name -match 'cmd|conhost|find|tasklist|ping|mormiview|setup|timeout' } | ForEach-Object { Write-Host "$($_.ProcessId) $($_.ParentProcessId) $($_.Name) $($_.CommandLine)" }
Write-Host '--- update folders left'; Get-ChildItem $env:TEMP -Filter 'mormiview-update*' | ForEach-Object { Write-Host $_.FullName }
Get-ChildItem (Split-Path $Dest) | ForEach-Object { Write-Host "$($_.Name) $($_.Length)" }
Get-Process mormiview -ErrorAction SilentlyContinue | Stop-Process -Force
Start-Sleep 2
if ($bad.Count) { Write-Host 'PROBLEMS:'; $bad | Select-Object -Unique | ForEach-Object { Write-Host "  $_" }; exit 1 }
Write-Host 'OK: updated, no console window, no web page'
