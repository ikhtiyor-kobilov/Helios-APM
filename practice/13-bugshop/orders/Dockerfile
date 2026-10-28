FROM python:3.12-alpine
WORKDIR /app
COPY requirements.txt .
RUN pip install --no-cache-dir -r requirements.txt
RUN opentelemetry-bootstrap -a install
COPY app.py .
EXPOSE 5000
CMD ["opentelemetry-instrument", "gunicorn", "-b", "0.0.0.0:5000", "-w", "2", "--threads", "4", "--timeout", "30", "app:app"]
