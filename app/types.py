from pydantic import BaseModel, Field, FiniteFloat


class RuuviTag(BaseModel):
    id: str = Field(description="The MAC address of the tag")
    temperature: FiniteFloat
    humidity: FiniteFloat
    pressure: FiniteFloat
    accelX: FiniteFloat | None = None
    accelY: FiniteFloat | None = None
    accelZ: FiniteFloat | None = None

    def with_pressure_kpa(self) -> RuuviTag:
        return RuuviTag(
            id=self.id,
            temperature=self.temperature,
            humidity=self.humidity,
            pressure=self.pressure / 1000.0,
        )


class GatewayData(BaseModel):
    tags: dict[str, RuuviTag]
    gw_mac: str


class GatewayHTTPrequest(BaseModel):
    data: GatewayData
