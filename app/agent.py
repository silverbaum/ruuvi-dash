from functools import lru_cache
from os import getenv

from openai import OpenAI
from pydantic import BaseModel, Field


class AnalysisException(Exception):
    """Analysis goofed"""


class AnalysisOutput(BaseModel):
    deviation: bool = Field(
        description="Whether or not the weather data shows severe deviations"
    )
    analysis: str = Field(description="Analysis of the weather data")


AI_MODEL: str = getenv("RUUVIDASH_AI_MODEL", "gpt-6.1-terra")
AI_REASONING_EFFORT: str = getenv("RUUVIDASH_AI_REASONING_EFFORT", "low")
# Free-form description of where the sensors are, e.g. "a summer cottage in
# Finland, mostly unoccupied on weekdays". Helps the model judge what's normal.
SITE_DESCRIPTION: str = getenv(
    "RUUVIDASH_SITE_DESCRIPTION", "a building with indoor and outdoor sensors"
)

INSTRUCTIONS = f"""
You are an agent that analyzes environmental data from RuuviTag bluetooth
sensors (temperature in °C, relative humidity in %, air pressure in kPa).

The sensors are located in {SITE_DESCRIPTION}.

Each sensor has a human-given name that describes where it is placed. The
names may be in Finnish, for example "keittiö" = kitchen, "ulkoilma" = outdoor
air, "yläkerta" = upstairs, "alakerta" = downstairs, "makuuhuone" = bedroom,
"olohuone" = living room, "sauna" = sauna, "kellari" = cellar, "vintti"/"ullakko"
= attic, "kuisti" = porch, "varasto" = storage. Use the names to infer what
each sensor is measuring, and judge every sensor against what is normal for
that kind of location and for this kind of site. Sensors without a name have
an unknown location.

The data you receive is pruned and summarized:
- a list of sensors with their names and the latest reading,
- long-term statistics (min / mean / max and sample count per day or week)
  covering the whole analysis window, which establish each sensor's normal
  range and daily rhythm,
- hourly means for the most recent hours, showing current short-term changes.

When analyzing:
- Compare recent behaviour to each sensor's own long-term baseline, not to
  the other sensors. A 15 °C daily swing is normal outdoors but alarming in
  a kitchen.
- Relate indoor readings to the outdoor sensor where possible (heating,
  insulation, condensation/mould risk when indoor humidity is high).
- Consider occupancy patterns typical for the site: e.g. a cottage may be
  kept at a low base temperature and warm up quickly when people arrive.
  Such step changes are normal, not deviations.
- Days with a very low sample count indicate data gaps (gateway offline),
  not real changes.
- Only set deviation=true for something that genuinely warrants attention,
  e.g. risk of freezing pipes, failed heating, unusual humidity, a sensor
  that appears broken, or values far outside the location's normal range.
- Refer to sensors by their names. Keep the answer concise and readable
  for a non-technical owner. If nothing is out of the ordinary, answer with
  a short, friendly observation about the data.
"""


@lru_cache(maxsize=1)
def get_client() -> OpenAI | None:
    try:
        client = OpenAI(api_key=getenv("OPENAI_API_KEY"))
        return client
    except Exception as e:
        print(f"Failed to create openai client: {e}")
        return None


def analyze_trends(data: str) -> AnalysisOutput:
    """Analyzes weather data from a summarized text of readings.
    @return AnalysisOutput
    @raises AnalysisException if the analysis could not be produced"""
    client = get_client()
    if client is None:
        raise AnalysisException("OpenAI client is not configured")
    try:
        res = client.responses.parse(
            model=AI_MODEL,
            reasoning={"effort": AI_REASONING_EFFORT},
            instructions=INSTRUCTIONS,
            input=[{"role": "user", "content": data}],
            text_format=AnalysisOutput,
        )
    except Exception as e:
        raise AnalysisException(f"Analysis request failed: {e}") from e
    if res.error is not None:
        raise AnalysisException(res.error.message)
    if res.output_parsed is None:
        raise AnalysisException("Failed to parse analysis output")
    return res.output_parsed
