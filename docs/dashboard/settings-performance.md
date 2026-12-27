---
title: "Settings: Performance"
---

# Settings: Performance

![The Performance page with the budget and the polling rates](../images/dashboard-settings-performance.png)

The tab **Performance** under *Settings*. Viewing it needs the permission
`view_diagnostics`. **Save** works only over HTTPS, and each row needs the
right of what it changes: `edit_setup` for the budget, the live update and
the learning level, `automations` for the rule checks and the regulator,
`system_actions` for the node agent and the device services.

## Save bar

The budget, the polling rates, the learning level and the compute time are
drafts until you save them. A bar at the bottom of the page lists every change
with its old and new value. Tap the text of the bar to show or hide the list.
**Save** applies all drafts at once, and **Discard** puts back the saved values.
The bar only appears while something is unsaved.

**Distribute evenly** stays in the card of the polling rates. It only fills the
draft, so the bar still has to be saved. It leaves the rows of the Home
Assistant ports unchanged.

While the measurement is running, a change of a rate or the limit first opens a
dialog. It says that the measurement is not finished yet and how long it has
run. The change only goes through with **Apply anyway** in the dialog.

## Budget and polling rates

Settings, Performance reads `/proc` and the cgroups of the node services every
15 seconds and keeps six hours of samples in memory only. After a restart the
measurement starts again. Proposals need six hours of measurement. Until then
the dialog described above appears before a rate or the limit changes.

The budget is the share of the CPU the node may use. The default limit is 60 %
on one core and 70 % from two cores. Warning signals such as throttling, high
temperature, little free RAM or swapping reduce the available budget by up to
40 points. You can change the limit in steps of 5 % between 20 and 95 %.

Every row is one polling rate with the steps the device allows. The lowest step
is the device limit of the service, for example 2 s for Shelly. The limit is stored as
`poll_floor_s` in the manifest of each service. The page of each service
states the source of its value.

Nothing changes without a click. After you save, the page records the change
and checks it for 15 minutes. If the 95th percentile of the measured load then
stays below the available budget, the check passes. If it does not, the page
shows the measurement instead of the estimate and makes the rollback the main
button. The rollback puts back the values from before the change. A row that
someone changed in the meantime is a conflict. The page then offers to roll
back only the other rows or to leave everything as it is. The last change is
kept in `performance/last-change.json` in the data directory and survives a
restart. A check that was running then measures again from the start.

If the node stays over the available budget for 30 minutes, the diagnostics
raise the finding **Performance over budget**. It clears after 10 minutes below
the budget minus 5 points. The measurement itself costs less than 0.5 % of one
core.

## Home Assistant ports

Each Home Assistant port that declares a polling rate has its own row in the
card of the polling rates. The choices are 1, 5, 15, 30, 60, 120 and 180
minutes, starting at the port floor. A custom value in minutes is possible up
to 6 hours. Changing a port row needs the right `system_actions`.

After you save, the page restarts the port. If the restart fails, the restart
stays pending under System.

Forecast.Solar with an API key can also choose 30 minutes. Its default is 60
minutes.

## Breakdown of the dashboard and automation load

In the card Measurements, the rows Dashboard and Automations open on a click.
They show what the load of that row is made of. The label next to the values says
how the shares were found.

**Dashboard (measured).** The dashboard times its own work in five parts:

| Part | What it covers |
|---|---|
| Push to browsers | building and sending the live update stream |
| Other requests | all web requests except the live update stream itself |
| MQTT input | processing each state message |
| Node agent | the regular runs of the node agent |
| Background | the other periodic jobs, such as storage checks, the sweep, the scheduler and the energy recorder |

The sixth entry is the garbage collection, read from the Go runtime. The parts add up
to the load of the dashboard, so each bar reads as a share of that row. Push also
shows the highest number of open browsers in the window. The live update stream
is left out of the request time because a connection stays open for hours and
would otherwise count as work the whole time.

**Automations (estimated).** The automation service does not time its rules
one by one. The page spreads the cost of the row "Checking rules" evenly over
all active rules and scenarios, and the cost of the row "Regulator" evenly over the
active scenarios that have a regulator. A scenario with a regulator appears in
both groups. Disabled entries do not count. Each group lists at most six entries,
the rest is shown as "more". The regulator row only exists while at least one
active scenario has a regulator.

Right after a start nothing is measured yet, and the rows look as before
without a button.

The split also feeds the cost model of the other rows. Live update takes the
push share of the dashboard, Node agent takes the node share, and the MQTT share
goes into the cost of each message. Requests and background work stay in the
base load. The garbage collection is spread over the parts in proportion, so
the sum of the rows does not change. The split is kept in memory only, like the
rest of the measurement.

## Learning level

The card Polling rates has the row **Learning features**. The level is one of
Automatic, Economical, Balanced and Full. Automatic lets the node choose. A
click on a level only changes the draft. **Save** in the bar saves it together
with the polling rates.

The effort of learning is part of the total load at the top. The measured share
is already counted there. When the draft level is higher or lower, the total
moves by the estimated difference, so you see the effect before you save. In the
card Measurements, learning is listed inside the breakdown of the dashboard,
with its detectors.

Each level has a target share of the load: 5 percent on Economical and 10
percent on the others. If the draft level would exceed its target, the page says
so, and the choice stays possible.

When the share stays below half of the target for 7 days in a row, the page marks
the next higher level as suggested. Selecting it puts it into the draft like any
other level.

Below the levels, the row **Compute time per round** sets how many seconds one
learning round may compute. **Automatic** takes the budget of the level, which is
2 seconds on Economical, 10 seconds on Balanced and 60 seconds on Full. The fixed
values are 2, 5, 10, 20 and 45 seconds. A fixed value is the same on every level,
so a higher level does not raise the estimate then. The round is saved with
**Save** like the level.

When an evaluation does not fit into a round, the learning pauses it and the page
names it under the rows. If a larger round would let all of them fit, the button
of that value is marked, and its title says that this value fits every evaluation
again. Without such a value, the page says that these evaluations need more time
than this node can give per round.
