from datetime import date, datetime
from decimal import Decimal
from typing import Any

ConfigType = dict[str, Any]
StateType = str | int | float | None
_ = (date, datetime, Decimal)
