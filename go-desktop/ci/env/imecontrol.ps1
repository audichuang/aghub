# A plain Windows text box that writes what it holds to -Out: the control for
# ime.ps1. When the input method composes here and not in aghub, aghub is at
# fault; when it composes in neither, the image cannot run it.
param([Parameter(Mandatory)][string]$Out)
Add-Type -AssemblyName System.Windows.Forms
$form = [Windows.Forms.Form]::new()
$form.Text = 'ime-control'
$form.TopMost = $true
$box = [Windows.Forms.TextBox]::new()
$box.Width = 280
$box.Font = [Drawing.Font]::new('Segoe UI', 14)
$form.Controls.Add($box)
# Where the focus goes to leave the first box.
$other = [Windows.Forms.TextBox]::new()
$other.Top = 60
$other.Width = 280
$form.Controls.Add($other)
$box.add_TextChanged({ [IO.File]::WriteAllText($Out, $box.Text) })
$form.add_Shown({ $form.Activate(); [void]$box.Focus() })
[Windows.Forms.Application]::Run($form)
