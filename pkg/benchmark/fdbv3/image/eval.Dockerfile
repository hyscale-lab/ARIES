# FDB-v3 evaluation sandbox: the pinned upstream v3 scripts, ffmpeg, NeMo and
# the parakeet-tdt-0.6b-v2 weights at a pinned revision, so evaluation runs
# offline except for the optional judge.
ARG BASE
FROM ${BASE}
ARG TORCH_VERSION
ARG NEMO_VERSION
ARG OPENAI_VERSION
ARG PYDUB_VERSION
ARG DOTENV_VERSION
ARG ASR_MODEL
ARG ASR_FILE
ARG ASR_REVISION
ARG ASR_SHA256
ENV PYTHONDONTWRITEBYTECODE=1 PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1 HF_HOME=/opt/hf
RUN apt-get update && apt-get install -y --no-install-recommends ffmpeg && rm -rf /var/lib/apt/lists/*
# CPU builds of torch keep the image small; a GPU is not needed for one
# example's ASR.
RUN printf 'torch==%s+cpu\ntorchaudio==%s+cpu\n' "${TORCH_VERSION}" "${TORCH_VERSION}" > /opt/torch-constraints.txt \
 && pip install --extra-index-url https://download.pytorch.org/whl/cpu -c /opt/torch-constraints.txt torch torchaudio \
 && pip install --extra-index-url https://download.pytorch.org/whl/cpu -c /opt/torch-constraints.txt "nemo_toolkit[asr]==${NEMO_VERSION}" "openai==${OPENAI_VERSION}" \
      "pydub==${PYDUB_VERSION}" "python-dotenv==${DOTENV_VERSION}"
# NeMo's from_pretrained reads the Hugging Face cache at refs/main first, so
# pointing that ref at the pinned revision makes upstream's model name load
# the pinned weights without network access.
RUN python -c "import sys; from huggingface_hub import hf_hub_download; print(hf_hub_download(sys.argv[1], sys.argv[2], revision=sys.argv[3]))" \
      "${ASR_MODEL}" "${ASR_FILE}" "${ASR_REVISION}" > /tmp/asr-path \
 && echo "${ASR_SHA256}  $(cat /tmp/asr-path)" | sha256sum -c - \
 && repo="${HF_HOME}/hub/models--$(echo "${ASR_MODEL}" | sed 's#/#--#g')" \
 && mkdir -p "${repo}/refs" && printf '%s' "${ASR_REVISION}" > "${repo}/refs/main" && rm /tmp/asr-path
ENV HF_HUB_OFFLINE=1 TRANSFORMERS_OFFLINE=1
COPY v3/ /opt/fdbv3/v3/
COPY aries_eval.py /opt/fdbv3/aries_eval.py
RUN python -c "import nemo.collections.asr, pydub, openai, dotenv" && mkdir -p /fdbv3/work
WORKDIR /fdbv3/work
