---
title: "Settings: Storage"
---

# Settings: Storage

![The Storage page with the drives, the storage health and the save interval](../images/dashboard-settings-storage-page.png)

The page **Storage** under *Settings*. The page is only shown when your account
has the permission *Manage storage* (`storage_manage`). The other pages are
listed on [Settings](settings.md).

The page has three cards:

- **Drives** shows the system drive with its usage and lets you set up an
  additional drive. How the setup works and what moves to the drive is described
  on [Additional drive](../operating/storage.md).
- **Storage health** shows the health and the expected lifetime of the system
  medium. Values that the medium reports are marked **Measured**. For a medium
  without vendor data the card shows an estimate, marked **Estimated**, which is
  not a failure date. The SD estimate needs at least 24 hours of observation.
  **Unavailable** means the medium gives no usable health data, for example when
  the root file system is not on an MMC medium. **Refresh** reads the values
  again.
- **Save running values** sets how often the most recent values of all devices
  are written to the drive, in seconds. After a restart the dashboard shows them
  again right away. A longer interval protects the SD card. The card tells how
  many writes a day the interval causes.
