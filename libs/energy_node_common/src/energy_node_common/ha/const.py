from enum import StrEnum

ATTR_ID = "id"
CONF_API_KEY = "api_key"
CONF_LATITUDE = "latitude"
CONF_LONGITUDE = "longitude"
CONF_HOST = "host"
CONF_NAME = "name"
CONF_PASSWORD = "password"
CONF_USERNAME = "username"


class Platform(StrEnum):
    SENSOR = "sensor"
    BINARY_SENSOR = "binary_sensor"
    SWITCH = "switch"
    NUMBER = "number"
    SELECT = "select"
    BUTTON = "button"


class UnitOfPower(StrEnum):
    WATT = "W"
    KILO_WATT = "kW"


class UnitOfEnergy(StrEnum):
    WATT_HOUR = "Wh"
    KILO_WATT_HOUR = "kWh"


class EntityCategory(StrEnum):
    CONFIG = "config"
    DIAGNOSTIC = "diagnostic"

CONF_CURRENCY = "currency"

EVENT_CORE_CONFIG_UPDATE = "core_config_updated"
