import logging
from functools import lru_cache
from inspect import cleandoc
from os import getenv

from openai import OpenAI
from pydantic import BaseModel, Field

log = logging.getLogger(__name__)

DEFAULT_MODEL = "gpt-5.6-luna"
DEFAULT_TIMEOUT_SECONDS = 30.0
ANALYSIS_INSTRUCTIONS = cleandoc(
    """
    You analyze climate data from Ruuvi Bluetooth sensors. Temperature and
    dew point are in °C, relative humidity in % and air pressure in kPa.
    Everything you get was computed in Python from every stored sample, for
    two periods: the focus period the user asked about and a baseline to
    compare it with. The baseline is either the longer period right before
    the focus period or, for the last hour, the same clock hour on previous
    days so the daily cycle cancels out; the first line gives exact times.
    The input holds:
    - the latest reading per sensor;
    - a comparison table per sensor and metric: sample count, mean, min,
      max, standard deviation and linear trend for the focus period, the
      same statistics for the baseline, and the mean change, also expressed
      in baseline standard deviations;
    - the sharpest rise and drop within 30 minutes per sensor and metric,
      with duration and end time, next to the sharpest ones in the baseline;
    - time buckets with mean, min and max for both periods. A wide min-max
      spread inside one bucket means something happened within it.
    Describe how the focus period differs from the baseline. Take numbers
    from the tables rather than estimating them. Use the buckets for shape
    and timing, such as heating and cooling cycles, and the sharp-change
    table for sudden events such as a window opened or a door left open.
    Read the metrics together: how they move relative to each other within
    a sensor, how sensors compare, and what the combination suggests, such
    as falling pressure ahead of a weather change, or relative humidity
    rising while dew point holds, which only means the air cooled. If the
    baseline is missing for a sensor, say so briefly and describe the focus
    period on its own.
    Set deviation only when the focus period departs severely from the
    baseline or contains clearly abnormal readings.
    Answer in one short paragraph of plain prose. If nothing stands out,
    give a brief, friendly observation about current conditions.
    """
)


class AnalysisException(Exception):
    pass


class AnalysisOutput(BaseModel):
    deviation: bool = Field(
        description="Whether or not the weather data shows severe deviations"
    )
    analysis: str = Field(description="Analysis of the weather data")


@lru_cache(maxsize=4)
def _build_client(api_key: str) -> OpenAI:
    return OpenAI(api_key=api_key, timeout=DEFAULT_TIMEOUT_SECONDS)


def get_client() -> OpenAI | None:
    api_key = (getenv("OPENAI_API_KEY") or "").strip()
    if not api_key:
        return None
    try:
        return _build_client(api_key)
    except Exception:
        log.exception("Failed to create OpenAI client")
        return None


def analyze_trends(
    csv_data: str,
    *,
    client: OpenAI | None = None,
    model: str | None = None,
) -> AnalysisOutput:
    active_client = client if client is not None else get_client()
    if active_client is None:
        raise AnalysisException("OpenAI client is not configured")

    active_model = model or getenv("OPENAI_MODEL") or DEFAULT_MODEL
    try:
        response = active_client.responses.parse(
            model=active_model,
            instructions=ANALYSIS_INSTRUCTIONS,
            input=[{"role": "user", "content": csv_data}],
            text_format=AnalysisOutput,
        )
    except Exception as exc:
        raise AnalysisException(f"Analysis request failed: {exc}") from exc

    if response.error is not None:
        raise AnalysisException(response.error.message)
    if response.output_parsed is None:
        raise AnalysisException("Failed to parse analysis output")
    return response.output_parsed
